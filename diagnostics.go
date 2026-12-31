// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"fmt"
	"golang.org/x/net/proxy"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const pageSize = 24
const maxDiagnosticWorkers = 2
const resultTTL = 30 * time.Minute

type tcpResult struct {
	ms int64
	ok bool
	at time.Time
}
type serviceResult struct {
	name string
	ms   int64
	code int
	at   time.Time
}
type diagnosticState struct {
	running     bool
	kind        string
	total, done int
	cancel      context.CancelFunc
	tcp         map[string]tcpResult
	services    []serviceResult
	serviceNode string
	serial      uint64
	summary     string
}

// RTT includes only TCP connection establishment, after public DNS resolution.
// This sends no VLESS credential or HTTP payload and makes no service-routing change.
func measureTCP(ctx context.Context, p profile) tcpResult {
	out := tcpResult{at: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	ips, e := addresses(ctx, p.Host)
	if e != nil {
		return out
	}
	dialer := net.Dialer{Timeout: 1800 * time.Millisecond}
	start := time.Now()
	for _, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		c, e := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(int(p.Port))))
		if e == nil {
			c.Close()
			out.ok = true
			out.ms = time.Since(start).Milliseconds()
			return out
		}
	}
	return out
}

// Test transport reachability from the confirmed tunnel. No user API keys are read or sent.
// A non-2xx response proves only the network path, not account access or region eligibility.
func measureServices(ctx context.Context, idx int, password string) []serviceResult {
	d, e := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", probePort+idx), &proxy.Auth{User: "jarvis", Password: password}, &net.Dialer{Timeout: 3 * time.Second})
	if e != nil {
		return nil
	}
	cd, ok := d.(proxy.ContextDialer)
	if !ok {
		return nil
	}
	tr := &http.Transport{DialContext: cd.DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 4 * time.Second, MaxResponseHeaderBytes: 32768}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var out []serviceResult
	for _, target := range []struct{ name, url string }{{"Google", "https://www.google.com/generate_204"}, {"Gemini", "https://generativelanguage.googleapis.com/v1beta/models?pageSize=1"}, {"YouTube", "https://www.youtube.com/"}} {
		if ctx.Err() != nil {
			break
		}
		v := serviceResult{name: target.name, at: time.Now()}
		req, e := http.NewRequestWithContext(ctx, "GET", target.url, nil)
		if e == nil {
			start := time.Now()
			res, e := client.Do(req)
			v.ms = time.Since(start).Milliseconds()
			if e == nil {
				v.code = res.StatusCode
				if target.name == "Gemini" {
					b, e := io.ReadAll(io.LimitReader(res.Body, 8193))
					if e == nil && len(b) <= 8192 && geminiReachable(res.StatusCode, res.Header.Get("Content-Type"), b) {
						v.name = "Gemini (keyless)"
					} else {
						v.name = "Gemini (отказ)"
					}
				}
				res.Body.Close()
			}
		}
		out = append(out, v)
	}
	return out
}
func (a *poolApp) cancelDiagnostic() {
	if a.diag.cancel != nil {
		a.diag.cancel()
	}
	a.diag.cancel = nil
	a.diag.serial++
	a.diag.running = false
	if a.diag.kind != "" {
		a.diag.summary = "Проверка остановлена"
	}
}
func (a *poolApp) diagnosticStart(kind string, total int) (context.Context, uint64) {
	a.diag.serial++
	ctx, cancel := context.WithCancel(context.Background())
	a.diag.cancel = cancel
	a.diag.running = true
	a.diag.kind = kind
	a.diag.total = total
	a.diag.done = 0
	a.diag.summary = "Проверка выполняется"
	if a.diag.tcp == nil {
		a.diag.tcp = map[string]tcpResult{}
	}
	return ctx, a.diag.serial
}
func (a *poolApp) cleanupTCP() {
	all, _ := a.s.allNodes()
	known := map[string]bool{}
	for _, n := range all {
		known[n.ID] = true
	}
	for id, r := range a.diag.tcp {
		if !known[id] || a.clock().Sub(r.at) > resultTTL {
			delete(a.diag.tcp, id)
		}
	}
}
func (a *poolApp) startTCP(source string) obj {
	if a.diag.running || a.rankCancel != nil {
		return msg("Уже выполняется проверка")
	}
	if !a.online() {
		return msg("Нет локальной IPv4-сети")
	}
	if n := available(); n >= 0 && n < 24*1024 {
		return msg("Недостаточно свободной памяти")
	}
	var nodes []candidate
	if source == "all" {
		nodes, _ = a.s.allNodes()
	} else {
		for _, g := range a.s.Groups {
			if g.ID == source {
				for _, raw := range g.Nodes {
					if p, e := parse(raw); e == nil {
						nodes = append(nodes, candidate{nodeID(raw), raw, p})
					}
				}
			}
		}
	}
	if len(nodes) == 0 {
		return msg("Нет пригодных узлов для TCP-проверки")
	}
	a.cleanupTCP()
	ctx, serial := a.diagnosticStart("TCP", len(nodes))
	go a.scanTCP(ctx, serial, nodes)
	return msg(fmt.Sprintf("TCP-проверка %d узлов запущена. До 2 одновременно; результат в списке узлов и Статусе диагностики.", len(nodes)))
}
func (a *poolApp) scanTCP(ctx context.Context, serial uint64, nodes []candidate) {
	jobs := make(chan candidate)
	var wg sync.WaitGroup
	run := a.tcpMeasure
	if run == nil {
		run = measureTCP
	}
	for i := 0; i < maxDiagnosticWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range jobs {
				if ctx.Err() != nil {
					return
				}
				if !a.online() || (available() >= 0 && available() < 16*1024) {
					a.mu.Lock()
					if a.diag.serial == serial && a.diag.cancel != nil {
						a.diag.cancel()
					}
					a.mu.Unlock()
					return
				}
				r := run(ctx, n.P)
				a.mu.Lock()
				if a.diag.serial == serial && ctx.Err() == nil {
					a.diag.tcp[n.ID] = r
					a.diag.done++
				}
				a.mu.Unlock()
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
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.diag.serial != serial {
		return
	}
	a.diag.running = false
	a.diag.cancel = nil
	if ctx.Err() != nil {
		a.diag.summary = "Проверка остановлена: сеть или память"
	} else {
		a.diag.summary = "TCP-проверка завершена"
	}
}
func (a *poolApp) startServices() obj {
	if a.diag.running || a.rankCancel != nil {
		return msg("Уже выполняется проверка")
	}
	if !a.online() {
		return msg("Нет локальной IPv4-сети")
	}
	if a.active < 0 || a.router == nil || a.active >= len(a.nodes) {
		return msg("Нет подтверждённого активного узла")
	}
	i := a.active
	id := a.nodes[i].ID
	password := a.probePass
	gen := a.generation
	ctx, serial := a.diagnosticStart("HTTPS", 3)
	a.diag.services = nil
	a.diag.serviceNode = id
	run := a.serviceMeasure
	if run == nil {
		run = measureServices
	}
	go func() {
		results := run(ctx, i, password)
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.diag.serial != serial {
			return
		}
		a.diag.running = false
		a.diag.cancel = nil
		if ctx.Err() != nil || a.generation != gen || a.active < 0 || a.nodes[a.active].ID != id {
			a.diag.summary = "Маршрут изменился; повторите проверку"
			a.diag.services = nil
			return
		}
		a.diag.services = results
		a.diag.done = len(results)
		a.diag.summary = "HTTPS-проверка завершена"
	}()
	return msg("Проверка Google, Gemini и YouTube через текущий подтверждённый узел. API-ключи не используются.")
}
func (a *poolApp) diagSummary() string {
	if a.diag.kind == "" {
		return "Диагностика ещё не выполнялась"
	}
	return fmt.Sprintf("%s: %s (%d/%d)", a.diag.kind, a.diag.summary, a.diag.done, a.diag.total)
}
func (a *poolApp) serviceSummary() string {
	if len(a.diag.services) == 0 {
		return "HTTPS-проверка сервисов ещё не выполнена"
	}
	if a.active < 0 || a.nodes[a.active].ID != a.diag.serviceNode {
		return "Маршрут изменился; повторите проверку сервисов"
	}
	parts := []string{"HTTPS через активный узел (без API-ключей)"}
	for _, r := range a.diag.services {
		if a.clock().Sub(r.at) > resultTTL {
			return "Результаты устарели; повторите проверку"
		}
		if r.code == 0 {
			parts = append(parts, r.name+": нет ответа")
		} else {
			parts = append(parts, fmt.Sprintf("%s: %d мс · HTTP %d", r.name, r.ms, r.code))
		}
	}
	parts = append(parts, "HTTP-ответ не подтверждает доступ к аккаунту или региону.")
	return strings.Join(parts, "\n")
}
func (a *poolApp) orderedSlots() []int {
	wanted, _ := a.s.nodes()
	order := []int{}
	seen := map[int]bool{}
	for _, w := range wanted {
		for j, n := range a.nodes {
			if n.ID == w.ID && !seen[j] {
				order = append(order, j)
				seen[j] = true
			}
		}
	}
	for j := range a.nodes {
		if !seen[j] {
			order = append(order, j)
		}
	}
	return order
}
func (a *poolApp) preferenceStatus() string {
	if a.s.Auto {
		return "Режим: авто только с допуском оператора; HTTPS не проверяет авторизацию"
	}
	if a.s.Preferred == "" {
		return "Приоритет: первый источник"
	}
	for i, n := range a.nodes {
		if n.ID != a.s.Preferred {
			continue
		}
		if i == a.active {
			return "Приоритет активен"
		}
		h := a.health[i]
		if h.checked.IsZero() {
			return "Приоритет: ещё не проверен"
		}
		if h.retry.After(a.clock()) {
			return "Приоритет: отказ HTTPS; повтор позже"
		}
		if h.lastGood == 0 {
			return fmt.Sprintf("Приоритет: HTTPS 0/2, отказ %d/3", h.bad)
		}
		if h.lastGood == 1 {
			return "Приоритет: HTTPS 1/2, подтверждения недостаточно"
		}
		if h.good < 2 {
			return "Приоритет: ожидает второго успешного цикла"
		}
		if a.manualPreferred != "" {
			return "Приоритет: подтверждён, ожидает смены маршрута"
		}
		if a.clock().Sub(a.lastSwitch) < 5*time.Minute {
			return "Приоритет: автоматическая пауза возврата"
		}
		return "Приоритет: требуется третий успешный цикл возврата"
	}
	return "Приоритет отсутствует в текущем пуле"
}
func (a *poolApp) nodeLabel(i int, raw string) string {
	p, e := parse(raw)
	if e != nil {
		return fmt.Sprintf("%d. несовместим", i+1)
	}
	id := nodeID(raw)
	s := fmt.Sprintf("%d. %s · %s · %s · %s", i+1, trustLabel(a.s.Trust[id]), p.Transport, p.Security, short(p.Host, 22))
	if a.active >= 0 && a.nodes[a.active].ID == id {
		s += " · активный"
	}
	if id == a.s.Preferred {
		s += " · приоритет"
	}
	for j, n := range a.nodes {
		if n.ID == id {
			h := a.health[j]
			if h.checked.IsZero() {
				s += " · VPN —"
			} else {
				s += fmt.Sprintf(" · HTTPS %d/2", h.lastGood)
			}
			break
		}
	}
	if r, ok := a.diag.tcp[id]; ok && a.clock().Sub(r.at) <= resultTTL {
		if r.ok {
			s += fmt.Sprintf(" · TCP %d мс", r.ms)
		} else {
			s += " · TCP нет ответа"
		}
	} else {
		s += " · TCP —"
	}
	if r, ok := a.probeReports[id]; ok && a.clock().Sub(r.at) < resultTTL {
		s += fmt.Sprintf(" · G:%d Y:%d", r.gemini.code, r.youtube.code)
	}
	s += a.latencyText(id)
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	return s
}
func (a *poolApp) groupPage(g group, page int) obj {
	start := page * pageSize
	if start < 0 || start >= len(g.Nodes) {
		return msg("Страница устарела")
	}
	end := start + pageSize
	if end > len(g.Nodes) {
		end = len(g.Nodes)
	}
	opts := []obj{}
	seen := map[string]bool{}
	for i := start; i < end; i++ {
		raw := g.Nodes[i]
		id := nodeID(raw)
		if seen[id] {
			continue
		}
		seen[id] = true
		opts = append(opts, obj{"label": a.nodeLabel(i, raw), "value": nodeID(raw)})
	}
	if start > 0 {
		opts = append(opts, obj{"label": "← Предыдущая страница", "value": fmt.Sprintf("page:%s:%d", g.ID, page-1)})
	}
	if end < len(g.Nodes) {
		opts = append(opts, obj{"label": "Следующая страница →", "value": fmt.Sprintf("page:%s:%d", g.ID, page+1)})
	}
	return obj{"prompt": obj{"step": "node", "type": "select", "label": fmt.Sprintf("Узлы %d–%d из %d · TCP до узла, HTTPS через узел", start+1, end, len(g.Nodes)), "options": opts}}
}
func (a *poolApp) navigatePage(value string) (obj, bool) {
	if !strings.HasPrefix(value, "page:") {
		return nil, false
	}
	v := strings.Split(value, ":")
	if len(v) != 3 {
		return msg("Страница устарела"), true
	}
	n, e := strconv.Atoi(v[2])
	if e != nil || n < 0 || n > maxStored/pageSize {
		return msg("Страница устарела"), true
	}
	for _, g := range a.s.Groups {
		if g.ID == v[1] {
			return a.groupPage(g, n), true
		}
	}
	return msg("Источник удалён"), true
}
