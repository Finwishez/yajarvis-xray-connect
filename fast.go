// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/net/proxy"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const attemptDeadline = 2 * time.Second
const rescueDeadline = 4500 * time.Millisecond
const rescueInterval = 10 * time.Second
const fastFresh = 2 * time.Minute
const rankFresh = 30 * time.Minute
const healthyHold = 5 * time.Minute

// Seven standbys at one probe per 20s (30s when idle) exceed fastFresh.
// Retain a bounded history for switch hysteresis only; never use it to
// validate or rank a route as fresh.
const standbyStreakGap = 5 * time.Minute

type rankedNode struct {
	ID    string `json:"id"`
	TCPms int64  `json:"tcp_ms"`
	At    int64  `json:"at"`
	OK    bool   `json:"ok"`
}
type verifiedMetric struct {
	ID string `json:"id"`
	MS int64  `json:"ms"`
	At int64  `json:"at"`
}
type latency struct {
	good    int
	ms      int64
	at      time.Time
	streak  int // consecutive material wins over the same active route
	against string
	gemini  probeResult
	youtube probeResult
}

func (s poolState) rankingValid(now time.Time) bool {
	return len(s.Ranking) > 0 && s.RankedAt > 0 && now.Sub(time.Unix(s.RankedAt, 0)) >= 0 && now.Sub(time.Unix(s.RankedAt, 0)) < rankFresh
}
func (a *poolApp) cancelRanking() {
	if a.rankCancel != nil {
		a.rankCancel()
	}
	a.rankCancel = nil
}

// All retained profiles are TCP probed, two concurrent at most. Only eligible candidates
// are accepted into the runtime shortlist; TCP never confirms VLESS usability.
func rankProfiles(ctx context.Context, s poolState, measure func(context.Context, profile) tcpResult, online func() bool) []rankedNode {
	nodes, e := s.eligibleNodes()
	if e != nil || len(nodes) == 0 {
		return nil
	}
	if measure == nil {
		measure = measureTCP
	}
	jobs := make(chan candidate, len(nodes))
	results := make(chan rankedNode, len(nodes))
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range jobs {
				if ctx.Err() != nil || !online() {
					return
				}
				if mem := available(); mem >= 0 && mem < 16*1024 {
					return
				}
				one, cancel := context.WithTimeout(ctx, attemptDeadline)
				m := measure(one, n.P)
				cancel()
				results <- rankedNode{ID: n.ID, TCPms: m.ms, OK: m.ok, At: time.Now().Unix()}
			}
		}()
	}
send:
	for _, n := range nodes {
		select {
		case <-ctx.Done():
			break send
		case jobs <- n:
		}
	}
	close(jobs)
	wg.Wait()
	close(results)
	var out []rankedNode
	for v := range results {
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].OK != out[j].OK {
			return out[i].OK
		}
		if out[i].TCPms == out[j].TCPms {
			return out[i].ID < out[j].ID
		}
		return out[i].TCPms < out[j].TCPms
	})
	return out
}

// Run ranking with an explicit bounded cancellation context. Call only while holding
// the controller mutex; release it before the network work and validate generation on return.
func (a *poolApp) prepareRank(s poolState) (poolState, error) {
	if !s.Auto {
		return s, nil
	}
	nodes, e := s.eligibleNodes()
	if e != nil {
		return s, e
	}
	if len(nodes) == 0 {
		return s, nil
	}
	if !a.online() {
		return s, nil
	}
	gen := a.generation
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	a.rankCancel = cancel
	a.status = "TCP: первичный отбор узлов; действующий маршрут сохраняется до проверки"
	measure := a.tcpMeasure
	online := a.online
	a.mu.Unlock()
	rank := rankProfiles(ctx, s, measure, online)
	wasCancelled := ctx.Err() != nil
	cancel()
	a.mu.Lock()
	a.rankCancel = nil
	if gen != a.generation || stopped(a.done) || wasCancelled {
		return s, context.Canceled
	}
	if !a.online() {
		return s, nil
	}
	if len(rank) != len(nodes) {
		a.status = "TCP-рейтинг неполный: прежний пул сохранён"
		return s, context.Canceled
	}
	s.Ranking = rank
	s.BatchOffset = 0
	s.Verified = nil
	s.RankedAt = a.clock().Unix()
	if a.diag.tcp == nil {
		a.diag.tcp = map[string]tcpResult{}
	}
	for _, r := range rank {
		a.diag.tcp[r.ID] = tcpResult{ok: r.OK, ms: r.TCPms, at: time.Unix(r.At, 0)}
	}
	if a.s.Active != "" {
		s.Active = a.s.Active
	}
	return s, nil
}

// The two TLS/HTTPS destinations share a hard deadline; request bodies/keys never leave
// the speaker. Only both expected response codes validate the candidate. A single
// success keeps an already-active route from being treated as a mass network failure.
// Gemini keyless request must produce the expected Google JSON, never HTML or
// a location/country restriction. A narrowly recognized missing-auth error proves
// network reachability only; it is NOT evidence that an account or Live API works.
type probeResult struct {
	code   int
	ms     int64
	result string
	ok     bool
}

func (p probeResult) text() string {
	if p.result == "" {
		return "нет данных"
	}
	if p.code > 0 {
		return fmt.Sprintf("%d %s", p.code, p.result)
	}
	return p.result
}
func geminiReachable(code int, ct string, body []byte) bool { return classifyGemini(code, ct, body).ok }
func classifyGemini(code int, ct string, body []byte) probeResult {
	r := probeResult{code: code, result: "неожиданный ответ"}
	if !strings.Contains(strings.ToLower(ct), "application/json") {
		r.result = "не JSON"
		return r
	}
	var d struct {
		Models json.RawMessage
		Error  struct {
			Code            int
			Status, Message string
			Details         []struct {
				Type                            string `json:"@type"`
				Reason, Domain, Locale, Message string
				Metadata                        map[string]string
			}
		}
	}
	if json.Unmarshal(body, &d) != nil {
		r.result = "неверный JSON"
		return r
	}
	if code == 200 {
		var models []json.RawMessage
		if len(d.Models) > 0 && d.Models[0] == '[' && json.Unmarshal(d.Models, &models) == nil {
			r.ok = true
			r.result = "модели"
		}
		return r
	}
	if d.Error.Code != code {
		r.result = "код JSON не совпадает"
		return r
	}
	m := strings.ToLower(d.Error.Message)
	for _, v := range []string{"location", "region", "country", "not available in", "not supported in", "geographic"} {
		if strings.Contains(m, v) {
			r.result = "региональный отказ"
			return r
		}
	}
	// Observed on a working test tunnel with no API credential. This is a
	// narrowly scoped TLS/API reachability marker, not authorization or region proof.
	if code == 403 && d.Error.Status == "PERMISSION_DENIED" && d.Error.Message == "Permission denied on the service." && len(d.Error.Details) == 2 {
		errInfo, localized := false, false
		for _, v := range d.Error.Details {
			if v.Type == "type.googleapis.com/google.rpc.ErrorInfo" && v.Reason == "ACCESS_DENIED" && v.Domain == "googleapis.com" && len(v.Metadata) == 1 && v.Metadata["service"] == "generativelanguage.googleapis.com" {
				errInfo = true
			}
			if v.Type == "type.googleapis.com/google.rpc.LocalizedMessage" && v.Locale == "en-US" && v.Message == "Permission denied on the service." {
				localized = true
			}
		}
		if errInfo && localized {
			r.ok = true
			r.result = "API доступен; keyless ACCESS_DENIED"
			return r
		}
	}
	missing := false
	for _, v := range d.Error.Details {
		switch v.Reason {
		case "API_KEY_MISSING", "CREDENTIALS_MISSING":
			missing = true
		case "LOCATION_POLICY_VIOLATED", "SERVICE_DISABLED", "API_KEY_INVALID", "API_KEY_SERVICE_BLOCKED", "API_KEY_IP_ADDRESS_BLOCKED", "API_KEY_HTTP_REFERRER_BLOCKED":
			r.result = "отказ политики"
			return r
		}
	}
	for _, v := range []string{"unregistered callers", "api key is required", "missing api key", "api key must be provided", "api key was not provided", "missing credentials", "request is missing required authentication credential"} {
		missing = missing || strings.Contains(m, v)
	}
	if missing && ((code == 403 && d.Error.Status == "PERMISSION_DENIED") || (code == 401 && d.Error.Status == "UNAUTHENTICATED") || (code == 400 && (d.Error.Status == "INVALID_ARGUMENT" || d.Error.Status == "UNAUTHENTICATED"))) {
		r.ok = true
		r.result = "нет ключа (ожидаемо)"
		return r
	}
	r.result = "отказ не классифицирован"
	return r
}
func classifyYouTube(code int, ct string, body []byte) probeResult {
	r := probeResult{code: code, result: "неожиданный HTTP"}
	if code != 200 {
		return r
	}
	if !strings.Contains(strings.ToLower(ct), "text/html") {
		r.result = "не HTML"
		return r
	}
	m := strings.ToLower(string(body))
	for _, v := range []string{"<title>before you continue", "<title>sign in", "<title>sorry", "<title>access denied", "<title>403", "<title>video unavailable", "<title>доступ запрещён"} {
		if strings.Contains(m, v) {
			r.result = "страница ограничения"
			return r
		}
	}
	title := strings.Contains(m, "<title>youtube</title>") || strings.Contains(m, "<title>youtube -")
	marker := strings.Contains(m, "ytcfg.set(") || strings.Contains(m, "ytinitialdata") || strings.Contains(m, `<meta name="application-name" content="youtube"`)
	if title && marker {
		r.ok = true
		r.result = "главная YouTube"
	} else {
		r.result = "нет признаков YouTube"
	}
	return r
}
func probeError(ctx context.Context, e error) string {
	var certificateErr *tls.CertificateVerificationError
	if errors.As(e, &certificateErr) {
		return "сертификат TLS отклонён"
	}
	var ne net.Error
	if ctx.Err() != nil || errors.Is(e, context.DeadlineExceeded) || (errors.As(e, &ne) && ne.Timeout()) {
		return "таймаут"
	}
	return "сбой сети/TLS"
}
func measureFast(ctx context.Context, idx int, password string) latency {
	return measureWithin(ctx, idx, password, attemptDeadline)
}
func measureWithin(ctx context.Context, idx int, password string, budget time.Duration) latency {
	r := latency{at: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	d, e := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", probePort+idx), &proxy.Auth{User: "jarvis", Password: password}, &net.Dialer{Timeout: budget})
	if e != nil {
		return r
	}
	cd, ok := d.(proxy.ContextDialer)
	if !ok {
		return r
	}
	tr := probeTransport(cd.DialContext, budget)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: budget, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return probePairWithin(ctx, budget, client, "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1", "https://www.youtube.com/generate_204", "https://www.youtube.com/")
}
func probeTransport(dial func(context.Context, string, string) (net.Conn, error), budget time.Duration) *http.Transport {
	// The parent context imposes one end-to-end ceiling across SOCKS, TLS,
	// headers, body and optional fallback. A shorter TLS-only timeout rejects
	// healthy peers that genuinely finish inside that same ceiling.
	return &http.Transport{DialContext: dial, DisableKeepAlives: true, TLSHandshakeTimeout: budget, MaxResponseHeaderBytes: 16384}
}
func probePair(ctx context.Context, client *http.Client, geminiURL, youtubeURL string, youtubeFallback ...string) latency {
	return probePairWithin(ctx, attemptDeadline, client, geminiURL, youtubeURL, youtubeFallback...)
}
func probePairWithin(ctx context.Context, budget time.Duration, client *http.Client, geminiURL, youtubeURL string, youtubeFallback ...string) latency {
	r := latency{at: time.Now(), gemini: probeResult{result: "таймаут"}, youtube: probeResult{result: "таймаут"}}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	type sample struct {
		gemini bool
		result probeResult
	}
	ch := make(chan sample, 2)
	for _, t := range []struct {
		url    string
		gemini bool
	}{{geminiURL, true}, {youtubeURL, false}} {
		go func(u string, g bool) {
			start := time.Now()
			res := probeResult{result: "сбой сети/TLS"}
			defer func() { res.ms = time.Since(start).Milliseconds(); ch <- sample{g, res} }()
			res = probeEndpoint(ctx, client, u, g, !g && len(youtubeFallback) > 0)
			if !g && !res.ok && res.result != "сертификат TLS отклонён" && len(youtubeFallback) > 0 && ctx.Err() == nil {
				res = probeEndpoint(ctx, client, youtubeFallback[0], false, false)
			}

		}(t.url, t.gemini)
	}
	save := func(s sample) {
		if s.gemini {
			r.gemini = s.result
		} else {
			r.youtube = s.result
		}
		if s.result.ok {
			r.good++
			r.ms += s.result.ms
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case s := <-ch:
			save(s)
		case <-ctx.Done():
			for {
				select {
				case s := <-ch:
					save(s)
				default:
					// Cancellation and worker replies race. Preserve the observed
					// wait for any missing result rather than displaying 0 ms.
					elapsed := time.Since(r.at).Milliseconds()
					for _, p := range []*probeResult{&r.gemini, &r.youtube} {
						if p.ms == 0 && p.code == 0 && p.result == "таймаут" {
							p.ms = elapsed
						}
					}
					if r.good > 0 {
						r.ms /= int64(r.good)
					}
					return r
				}
			}
		}
	}
	if r.good > 0 {
		r.ms /= int64(r.good)
	}
	return r
}
func probeEndpoint(ctx context.Context, client *http.Client, u string, g, expect204 bool) probeResult {
	res := probeResult{result: "сбой сети/TLS"}
	req, e := http.NewRequestWithContext(ctx, "GET", u, nil)
	if e != nil {
		return res
	}
	if !g && !expect204 {
		req.Header.Set("Accept", "text/html")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	}
	resp, e := client.Do(req)
	if e != nil {
		res.result = probeError(ctx, e)
		return res
	}
	defer resp.Body.Close()
	res.code = resp.StatusCode
	if g {
		body, e := io.ReadAll(io.LimitReader(resp.Body, 8193))
		if e != nil {
			res.result = probeError(ctx, e)
			return res
		}
		if len(body) > 8192 {
			res.result = "слишком большой JSON"
			return res
		}
		return classifyGemini(resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if expect204 {
		if resp.StatusCode == 204 {
			res.ok = true
			res.result = "generate_204"
		} else {
			res.result = "неожиданный generate_204"
		}
		return res
	}
	if resp.StatusCode != 200 {
		res.result = "неожиданный HTTP"
		return res
	}
	buf := make([]byte, 0, 65536)
	block := make([]byte, 4096)
	for len(buf) < cap(buf) {
		n, e := resp.Body.Read(block[:min(len(block), cap(buf)-len(buf))])
		buf = append(buf, block[:n]...)
		res = classifyYouTube(resp.StatusCode, resp.Header.Get("Content-Type"), buf)
		if res.ok || res.result == "страница ограничения" || res.result == "не HTML" {
			return res
		}
		if e != nil {
			if !errors.Is(e, io.EOF) {
				res.result = probeError(ctx, e)
			}
			return res
		}
	}
	return res
}
func (a *poolApp) fastOrder(exclude int, now time.Time) []int {
	order := a.orderedSlots()
	out := []int{}
	for _, j := range order {
		if j != exclude && !a.health[j].retry.After(now) && (!a.s.Strict || !a.s.Auto || a.s.Trust[a.nodes[j].ID] == "confirmed") {
			out = append(out, j)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a1, b1 := a.fastMetrics[a.nodes[out[i]].ID], a.fastMetrics[a.nodes[out[j]].ID]
		af := a1.good == 2 && now.Sub(a1.at) < fastFresh
		bf := b1.good == 2 && now.Sub(b1.at) < fastFresh
		if af != bf {
			return af
		}
		return af && a1.ms < b1.ms
	})
	return out
}
func (a *poolApp) recordFast(i int, v latency) {
	if a.fastMetrics == nil {
		a.fastMetrics = map[string]latency{}
	}
	id := a.nodes[i].ID
	old := a.fastMetrics[id]
	if gap := v.at.Sub(old.at); v.good == 2 && old.good == 2 && gap >= 0 && gap < fastFresh {
		v.ms = (v.ms + old.ms*2) / 3
	}
	a.fastMetrics[id] = v
	a.recordProbeReport(id, v)
	h := &a.health[i]
	h.checked = v.at
	h.lastGood = v.good
	if v.good == 2 {
		h.good++
		h.partial = 0
		h.bad = 0
		h.retry = time.Time{}
	} else if v.good == 0 {
		h.good = 0
		h.partial = 0
		h.bad++
		h.retry = v.at.Add(30 * time.Second)
	} else {
		h.good = 0
		h.partial++
		h.bad = 0
	}
}
func (a *poolApp) runFastAttempt(gen uint64, idx int, pass string) (latency, bool) {
	return a.runAttempt(gen, idx, pass, attemptDeadline)
}
func (a *poolApp) runAttempt(gen uint64, idx int, pass string, budget time.Duration) (latency, bool) {
	run := a.fastProbe
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	var v latency
	if run == nil {
		v = measureWithin(ctx, idx, pass, budget)
	} else {
		v = run(ctx, idx, pass)
	}
	cancel()
	a.mu.Lock()
	if !a.online() {
		a.markLinkDown()
		return latency{}, false
	}
	if gen != a.generation || a.router == nil || stopped(a.done) {
		return latency{}, false
	}
	v.at = a.clock()
	a.recordFast(idx, v)
	return v, true
}

// Slow recovery never grants trust. A valid HTTP response that explicitly
// denies access is not a "slow" response; only transport/timeout failures qualify.
func (v latency) softFailure() bool {
	if v.good == 2 {
		return false
	}
	for _, p := range []probeResult{v.gemini, v.youtube} {
		if !p.ok && (p.code != 0 || (p.result != "таймаут" && p.result != "сбой сети/TLS")) {
			return false
		}
	}
	return true
}
func (v latency) doubleTimeout() bool {
	return v.good == 0 && v.gemini.code == 0 && v.youtube.code == 0 && v.gemini.result == "таймаут" && v.youtube.result == "таймаут"
}
func (a *poolApp) allowRescue(i int) bool {
	if i < 0 || i >= len(a.nodes) || a.s.Trust[a.nodes[i].ID] != "confirmed" {
		return false
	}
	v := a.fastMetrics[a.nodes[i].ID]
	age := a.clock().Sub(v.at)
	return age >= 0 && age < time.Minute && v.softFailure()
}

// At most ONE extended check per cycle. Retry candidates round-robin, not only
// the fastest TCP endpoint. A previous 2/2 on this link permits narrowly
// bounded grace for a double TIMEOUT only. No new or revoked route is opened.
func (a *poolApp) rescue(gen uint64, pass string, grace int) bool {
	idx := -1
	if !a.clock().Before(a.nextRescue) {
		if grace >= 0 && grace == a.active && a.allowRescue(grace) {
			idx = grace
		} else {
			list := a.orderedSlots()
			for k := range list {
				at := (a.rescueCursor + k) % len(list)
				i := list[at]
				if a.allowRescue(i) {
					idx = i
					a.rescueCursor = (at + 1) % len(list)
					break
				}
			}
		}
	}
	if a.active >= 0 && (idx != a.active || grace != a.active) {
		a.choose(-1)
	}
	if idx < 0 {
		return false
	}
	a.nextRescue = a.clock().Add(rescueInterval)
	a.status = "Повторная HTTPS-проверка с увеличенным таймаутом"
	v, ok := a.runAttempt(gen, idx, pass, rescueDeadline)
	if !ok {
		return true
	} // owner/stop/link change owns new state
	if v.good == 2 && a.s.Trust[a.nodes[idx].ID] == "confirmed" {
		a.choose(idx)
		a.lastRescuedID = a.nodes[idx].ID
		a.lastFast = a.clock()
		return true
	}
	if a.active >= 0 {
		a.choose(-1)
	}
	return false
}
func (a *poolApp) rotateFailedBatch() {
	if !a.s.Auto || a.active >= 0 || a.pendingRefresh || a.rankCancel != nil || !a.online() || !a.s.rankingValid(a.clock()) || len(a.s.Ranking) <= maxNodes || a.clock().Before(a.nextBatchAt) {
		return
	}
	for _, h := range a.health {
		if h.bad < 1 && h.lastGood != 1 {
			return
		}
	}
	s := clonePool(a.s)
	n := s.BatchOffset + maxNodes
	if s.BatchOffset == 0 && s.Active != "" {
		n = maxNodes - 1
	}
	if n >= len(s.Ranking) {
		if !a.wrapPending {
			a.wrapPending = true
			a.nextBatchAt = a.clock().Add(30 * time.Second)
			return
		}
		n = 0
		a.wrapPending = false
	}
	s.BatchOffset = n
	s.Active = ""
	s.Verified = nil
	a.nextBatchAt = a.clock().Add(2 * time.Second)
	if e := a.apply(s); e != nil {
		a.status = "Предыдущий пул сохранён; следующий пакет недоступен"
		return
	}
	a.status = fmt.Sprintf("Предыдущие кандидаты недоступны; проверяем следующую группу (%d/%d)", n+1, len(s.Ranking))
}
func (a *poolApp) fastCycle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.s.Auto || !a.s.Enabled || a.router == nil || a.busy || len(a.nodes) == 0 {
		return
	}
	if !a.online() {
		a.markLinkDown()
		return
	}
	if !a.recoverLink() {
		return
	}
	gen, pass, now := a.generation, a.probePass, a.clock()
	a.busy = true
	defer func() { a.busy = false }()
	active := a.active
	if active >= 0 && a.s.Strict && a.s.Trust[a.nodes[active].ID] != "confirmed" {
		a.choose(-1)
		active = -1
	}
	if active >= 0 {
		// A queued wake from rebuilding the engine must not immediately invalidate
		// a just-proven slow route and then prohibit its only suitable recheck by
		// the rescue rate limit. Only fresh 2/2 on this exact active ID qualifies.
		if a.lastRescuedID == a.nodes[active].ID && now.Before(a.nextRescue) && a.fastMetrics[a.lastRescuedID].good == 2 {
			return
		}
		// Keep background load small: when no user connections for a minute,
		// probe every 30s instead of every 5s. New request activity restores fast polling.
		lastUse := a.router.lastUse.Load()
		if lastUse == 0 || now.Sub(time.Unix(lastUse, 0)) > time.Minute {
			if !a.lastFast.IsZero() && a.fastMetrics[a.nodes[active].ID].good == 2 && now.Sub(a.lastFast) < 30*time.Second {
				return
			}
		}
		a.lastFast = now
		prior := a.fastMetrics[a.nodes[active].ID]
		v, ok := a.runFastAttempt(gen, active, pass)
		if !ok {
			return
		}
		// Fail closed on a protocol/policy refusal even if the other target worked.
		hard := func(p probeResult) bool {
			return !p.ok && (p.code != 0 || p.result == "сертификат TLS отклонён")
		}
		hardPartial := v.good == 1 && (hard(v.gemini) || hard(v.youtube))
		if v.good == 0 || hardPartial || (v.good == 1 && a.health[active].partial >= 2) {
			grace := -1
			age := a.clock().Sub(prior.at)
			if prior.good == 2 && age >= 0 && age < fastFresh && a.s.Trust[a.nodes[active].ID] == "confirmed" && v.doubleTimeout() {
				grace = active
			} else {
				a.choose(-1)
			}
			for n, i := range a.fastOrder(active, a.clock()) {
				// Do not retain an uncertain route through a long series of reserve probes.
				if n > 0 && grace >= 0 {
					a.choose(-1)
					grace = -1
				}
				v, ok = a.runFastAttempt(gen, i, pass)
				if !ok {
					return
				}
				if v.good == 2 {
					a.choose(i)
					return
				}
			}
			if a.rescue(gen, pass, grace) {
				return
			}
			a.status = "Все проверенные кандидаты недоступны; выход закрыт"
			a.rotateFailedBatch()
			return
		}
		if v.good == 1 {
			a.status = "Активный узел отвечает частично (HTTPS 1/2); сохраняем маршрут"

			return
		}
		a.status = fmt.Sprintf("Проверен узел %d/%d (%s)", active+1, len(a.nodes), a.nodes[active].P.Transport)
		// Healthy active route is sampled every 5s. Sample at most one standby every 20s;
		// switch only on sustained large advantage and after hold-down.
		if now.Sub(a.lastStandby) < 20*time.Second {
			return
		}
		a.lastStandby = now
		order := a.fastOrder(active, now)
		if len(order) == 0 {
			return
		}
		// fastOrder is re-sorted after each HTTPS observation: walking a
		// numeric cursor through it can starve peers. Choose the least recently
		// sampled eligible standby, keeping rank as the tie-break only.
		idx := order[0]
		for _, j := range order[1:] {
			if a.health[j].checked.Before(a.health[idx].checked) {
				idx = j
			}
		}
		id, currentID := a.nodes[idx].ID, a.nodes[active].ID
		priorStandby := a.fastMetrics[id]
		sample, ok := a.runFastAttempt(gen, idx, pass)
		if !ok {
			return
		}
		b, cur := a.fastMetrics[id], a.fastMetrics[currentID]
		significant := func(ms int64) bool { return ms*100 < cur.ms*65 && cur.ms-ms >= 80 }
		if b.good == 2 && significant(sample.ms) && significant(b.ms) {
			b.against, b.streak = currentID, 1
			gap := b.at.Sub(priorStandby.at)
			if priorStandby.against == currentID && priorStandby.streak > 0 && !priorStandby.at.Before(a.lastSwitch) && gap >= 0 && gap < standbyStreakGap {
				b.streak = priorStandby.streak + 1
			}
			a.fastMetrics[id] = b
			if b.streak >= 3 && now.Sub(a.lastSwitch) >= healthyHold {
				a.choose(idx)
			}
		}
		return
	}
	// Cold start: if no fresh HTTPS score exists, qualify all shortlisted candidates and
	// choose smallest actual RTT. During failover, prefer cached verified RTT and try the
	// ranked reserve immediately; every attempt must still succeed before traffic is opened.
	order := a.fastOrder(-1, now)
	// On restart with a fresh cache, revalidate the fastest previously measured
	// candidate first. No saved result alone can ever open the data route.
	cached := false
	for _, i := range order {
		v := a.fastMetrics[a.nodes[i].ID]
		if v.good == 2 && now.Sub(v.at) < fastFresh {
			cached = true
			break
		}
	}
	if cached {
		for _, i := range order {
			v, ok := a.runFastAttempt(gen, i, pass)
			if !ok {
				return
			}
			if v.good == 2 {
				a.choose(i)
				return
			}
		}
		if a.rescue(gen, pass, -1) {
			return
		}
		a.status = "Все проверенные кандидаты недоступны; выход закрыт"
		a.rotateFailedBatch()
		return
	}
	best := -1
	var bestMs int64
	for _, i := range order {
		v, ok := a.runFastAttempt(gen, i, pass)
		if !ok {
			return
		}
		if v.good == 2 {
			ms := a.fastMetrics[a.nodes[i].ID].ms
			if best < 0 || ms < bestMs {
				best, bestMs = i, ms
			}
		}
	}
	if best >= 0 {
		a.choose(best)
	} else {
		if a.rescue(gen, pass, -1) {
			return
		}
		a.status = "Нет подтверждённого доступного узла; выход закрыт"
		a.rotateFailedBatch()
	}
}
func (a *poolApp) latencyText(id string) string {
	if v, ok := a.fastMetrics[id]; ok && a.clock().Sub(v.at) < fastFresh {
		if v.good == 2 {
			return fmt.Sprintf(" · HTTPS %d мс", v.ms)
		}
		return fmt.Sprintf(" · HTTPS %d/2", v.good)
	}
	return ""
}

func (a *poolApp) currentRTT() string {
	if a.active >= 0 && a.active < len(a.nodes) {
		return a.latencyText(a.nodes[a.active].ID)
	}
	return ""
}

func (a *poolApp) recordProbeReport(id string, v latency) {
	if a.probeReports == nil {
		a.probeReports = map[string]latency{}
	}
	if len(a.probeReports) >= maxGroups*maxStored {
		all, _ := a.s.allNodes()
		known := map[string]bool{}
		for _, n := range all {
			known[n.ID] = true
		}
		for k := range a.probeReports {
			if !known[k] {
				delete(a.probeReports, k)
			}
		}
	}
	a.probeReports[id] = v
}
func (a *poolApp) probeReport(id string) string {
	v, ok := a.probeReports[id]
	if !ok || a.clock().Sub(v.at) > resultTTL {
		return ""
	}
	return fmt.Sprintf("Gemini: %s (%dмс); YouTube: %s (%dмс)", v.gemini.text(), v.gemini.ms, v.youtube.text(), v.youtube.ms)
}
func (a *poolApp) routeProbeSummary() string {
	all, _ := a.s.allNodes()
	confirmed, rejected, checked := 0, 0, 0
	for _, n := range all {
		switch a.s.Trust[n.ID] {
		case "confirmed":
			confirmed++
		case "rejected":
			rejected++
		}
		if a.probeReport(n.ID) != "" {
			checked++
		}
	}
	line := fmt.Sprintf("Допуск оператора: %d; отклонены: %d; HTTPS: %d/%d.", confirmed, rejected, checked, len(all))
	if a.active >= 0 && a.active < len(a.nodes) {
		id := a.nodes[a.active].ID
		line += " Активный " + id[:8] + " (" + trustLabel(a.s.Trust[id]) + ")."
		if r := a.probeReport(id); r != "" {
			line += "\n" + r
		}
	}
	return line
}
