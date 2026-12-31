package main

import (
	"context"
	"fmt"
	"github.com/xtls/xray-core/core"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const missingAuthJSON = `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"Method doesn't allow unregistered callers (callers without established identity). Please use API Key."}}`

func TestGeminiKeylessClassifier(t *testing.T) {
	for _, c := range []struct {
		code     int
		ct, body string
		want     bool
	}{{403, "application/json", missingAuthJSON, true}, {403, "application/json", `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"User location is not supported"}}`, false}, {403, "text/html", `<html>unregistered callers</html>`, false}, {403, "application/json", `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"Access blocked"}}`, false}, {401, "application/json", `{"error":{"code":401,"status":"UNAUTHENTICATED","message":"Missing credentials"}}`, true}, {400, "application/json", `{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"User location is not supported"}}`, false}, {404, "application/json", `{"error":{"code":404,"status":"NOT_FOUND"}}`, false}, {200, "application/json", `{"models":[]}`, true}, {200, "text/html", `<html>blocked</html>`, false}} {
		if got := geminiReachable(c.code, c.ct, []byte(c.body)); got != c.want {
			t.Fatal(c.code, c.ct, got)
		}
	}
}
func TestPairDeadline(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gemini":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(403)
			fmt.Fprint(w, missingAuthJSON)
		case "/youtube":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><title>YouTube</title><script>ytcfg.set({})</script></html>`)
		case "/blocked":
			w.WriteHeader(403)
		default:
			select {
			case <-r.Context().Done():
			case <-time.After(4 * time.Second):
			}
		}
	}))
	defer server.Close()
	c := server.Client()
	ctx := context.Background()
	good := probePair(ctx, c, server.URL+"/gemini", server.URL+"/youtube")
	if good.good != 2 || good.gemini.code != 403 || good.youtube.code != 200 {
		t.Fatal("pair not validated")
	}
	if probePair(ctx, c, server.URL+"/gemini", server.URL+"/blocked").good != 1 {
		t.Fatal("blocked endpoint accepted")
	}
	start := time.Now()
	r := probePair(ctx, c, server.URL+"/gemini", server.URL+"/hang")
	if r.good != 1 || time.Since(start) > 2300*time.Millisecond {
		t.Fatal("deadline or partial", r, time.Since(start))
	}
}
func fastFixture(t *testing.T) *poolApp {
	a := fakeApp(t)
	s := poolState{Auto: true, Enabled: true, Groups: []group{{ID: "g", Nodes: []string{rawNode(0), rawNode(1), rawNode(2)}}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	return a
}
func TestFastestThenImmediateReserve(t *testing.T) {
	a := fastFixture(t)
	defer a.halt()
	a.fastProbe = func(ctx context.Context, i int, _ string) latency {
		return latency{good: 2, ms: []int64{200, 50, 100}[i]}
	}
	a.fastCycle()
	if a.active != 1 {
		t.Fatal("fastest not selected", a.active)
	}
	var attempts []int
	a.fastProbe = func(ctx context.Context, i int, _ string) latency {
		attempts = append(attempts, i)
		if i == 1 {
			<-ctx.Done()
			return latency{}
		}
		if a.router.selected.Load() != 0 {
			t.Error("unconfirmed route open during failover")
		}
		return latency{good: 2, ms: 100}
	}
	start := time.Now()
	a.fastCycle()
	elapsed := time.Since(start)
	if a.active != 2 || fmt.Sprint(attempts) != "[1 2]" || elapsed > 2300*time.Millisecond || elapsed < 1900*time.Millisecond {
		t.Fatal("fast reserve", a.active, attempts, elapsed)
	}
	t.Logf("first failed at 2s, second validated and active in %v", elapsed)
	a.fastProbe = func(context.Context, int, string) latency { return latency{} }
	a.fastCycle()
	if a.active != -1 || a.router.selected.Load() != 0 {
		t.Fatal("all-down did not fail closed")
	}
	calls := 0
	a.online = func() bool { return false }
	a.fastProbe = func(context.Context, int, string) latency { calls++; return latency{good: 2, ms: 1} }
	a.fastCycle()
	if calls != 0 || a.active != -1 || !strings.Contains(a.status, "IPv4") {
		t.Fatal("local network outage triggered failover")
	}
}
func TestFastHysteresis(t *testing.T) {
	a := fastFixture(t)
	defer a.halt()
	now := time.Now()
	a.clock = func() time.Time { return now }
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		return latency{good: 2, ms: []int64{100, 105, 110}[i]}
	}
	a.fastCycle()
	if a.active != 0 {
		t.Fatal("initial route")
	}
	now = now.Add(6 * time.Minute)
	a.fastProbe = func(_ context.Context, i int, _ string) latency { return latency{good: 2, ms: []int64{100, 95, 90}[i]} }
	for i := 0; i < 8; i++ {
		a.fastCycle()
		now = now.Add(21 * time.Second)
	}
	if a.active != 0 {
		t.Fatal("jitter caused switch")
	}
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		return latency{good: 2, ms: []int64{300, 20, 280}[i]}
	}
	for i := 0; i < 16; i++ {
		a.fastCycle()
		now = now.Add(21 * time.Second)
	}
	if a.active != 1 {
		t.Fatal("large sustained benefit not chosen", a.active)
	}
}
func TestRankFullAndCache(t *testing.T) {
	var rows []string
	for i := 0; i < 128; i++ {
		rows = append(rows, rawNode(i))
	}
	s := poolState{Auto: true, Enabled: true, Active: nodeID(rows[0]), Groups: []group{{ID: "g", Nodes: rows}}}
	var n, workers, peak atomic.Int32
	rank := rankProfiles(context.Background(), s, func(_ context.Context, p profile) tcpResult {
		count := workers.Add(1)
		defer workers.Add(-1)
		for x := peak.Load(); count > x && !peak.CompareAndSwap(x, count); x = peak.Load() {
		}
		idx := 0
		fmt.Sscanf(p.Host, "node%d.example.org", &idx)
		n.Add(1)
		return tcpResult{ok: idx != 127, ms: int64(128 - idx), at: time.Now()}
	}, func() bool { return true })
	if n.Load() != 128 || peak.Load() > 2 || len(rank) != 128 || rank[0].ID != nodeID(rows[126]) || rank[127].OK {
		t.Fatal("rank coverage", n.Load(), peak.Load(), len(rank))
	}
	s.Ranking = rank
	s.RankedAt = time.Now().Unix()
	nodes, e := s.nodes()
	if e != nil || len(nodes) != 8 || nodes[0].ID != nodeID(rows[126]) || nodes[7].ID != s.Active {
		t.Fatal("shortlist or retained reserve")
	}
	a := fastFixture(t)
	defer a.halt()
	a.s.Strict = true
	a.s.Trust = map[string]string{}
	for _, n := range a.nodes {
		a.s.Trust[n.ID] = "confirmed"
	}
	time0 := time.Now()
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		return latency{good: 2, ms: []int64{200, 50, 100}[i]}
	}
	a.fastCycle()
	saved, e := readPool(a.path)
	if e != nil || len(saved.Verified) != 3 {
		t.Fatal("verified cache persistence", e)
	}
	b := newPool(filepath.Join(t.TempDir(), "pool.json"))
	b.starter = func([]candidate, string, string) (*core.Instance, *poolRouter, error) { return nil, &poolRouter{}, nil }
	b.online = func() bool { return true }
	b.clock = func() time.Time { return time0.Add(1 * time.Second) }
	if e = b.apply(saved); e != nil {
		t.Fatal(e)
	}
	if b.router.selected.Load() != 0 {
		t.Fatal("cache opened route before probe")
	}
	count := 0
	b.fastProbe = func(_ context.Context, i int, _ string) latency {
		count++
		if i != 1 {
			t.Error("cache not ordered by RTT")
		}
		return latency{good: 2, ms: 60}
	}
	b.fastCycle()
	if b.active != 1 || count != 1 {
		t.Fatal("restart revalidation", b.active, count)
	}
	b.halt()
}
func TestRotateBatchAfterAllDown(t *testing.T) {
	a := fakeApp(t)
	defer a.halt()
	now := time.Now()
	a.clock = func() time.Time { return now }
	s := poolState{Auto: true, Enabled: true, RankedAt: now.Unix(), Groups: []group{{ID: "g"}}}
	for i := 0; i < 20; i++ {
		raw := rawNode(i)
		s.Groups[0].Nodes = append(s.Groups[0].Nodes, raw)
		s.Ranking = append(s.Ranking, rankedNode{ID: nodeID(raw), TCPms: int64(i + 1), At: now.Unix(), OK: true})
	}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	a.fastProbe = func(context.Context, int, string) latency { return latency{} }
	a.fastCycle()
	if a.active != -1 || a.router.selected.Load() != 0 || a.s.BatchOffset != 8 || a.nodes[0].ID != nodeID(rawNode(8)) {
		t.Fatal("next batch not loaded fail-closed", a.s.BatchOffset, a.active)
	}
	now = now.Add(3 * time.Second)
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		if i == 2 {
			return latency{good: 2, ms: 100}
		}
		return latency{}
	}
	a.fastCycle()
	if a.active != 2 || a.nodes[a.active].ID != nodeID(rawNode(10)) {
		t.Fatal("later ranked candidate not selected")
	}
}

func TestYouTubeHomepageClassifier(t *testing.T) {
	for _, c := range []struct {
		code     int
		ct, body string
		want     bool
	}{
		{200, "text/html", `<!doctype html><title>YouTube</title><script>ytcfg.set({})</script><a href="https://accounts.google.com/ServiceLogin">Sign in</a>`, true},
		{200, "text/html", `<title>Before you continue to YouTube</title><script>ytcfg.set({})</script>`, false},
		{200, "text/html", `<title>YouTube</title><p>blocked</p>`, false},
		{200, "text/html", `<html>generic proxy error</html>`, false},
		{302, "text/html", `<title>YouTube</title><script>ytcfg.set({})</script>`, false},
		{200, "application/json", `<title>YouTube</title><script>ytcfg.set({})</script>`, false},
	} {
		if got := classifyYouTube(c.code, c.ct, []byte(c.body)); got.ok != c.want {
			t.Fatal(c.code, got.result)
		}
	}
}

const observedKeyless = `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"Permission denied on the service.","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"ACCESS_DENIED","domain":"googleapis.com","metadata":{"service":"generativelanguage.googleapis.com"}},{"@type":"type.googleapis.com/google.rpc.LocalizedMessage","locale":"en-US","message":"Permission denied on the service."}]}}`

func TestObservedKeyless(t *testing.T) {
	r := classifyGemini(403, "application/json", []byte(observedKeyless))
	if !r.ok || !strings.Contains(r.result, "ACCESS_DENIED") {
		t.Fatal(r)
	}
	for _, x := range []string{
		strings.Replace(observedKeyless, "generativelanguage.googleapis.com", "other.googleapis.com", 1),
		strings.Replace(observedKeyless, "googleapis.com", "untrusted.example", 1),
		strings.Replace(observedKeyless, "Permission denied on the service.", "User location is not supported", 1),
		strings.Replace(observedKeyless, `"service":"generativelanguage.googleapis.com"`, `"service":"generativelanguage.googleapis.com","region":"blocked"`, 1),
		strings.Replace(observedKeyless, "en-US", "xx-XX", 1),
	} {
		if classifyGemini(403, "application/json", []byte(x)).ok {
			t.Fatal("unobserved variant accepted")
		}
	}
}
func TestYouTubeFallback(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gemini":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(403)
			fmt.Fprint(w, observedKeyless)
		case "/204":
			w.WriteHeader(204)
		case "/bad204":
			w.WriteHeader(404)
		case "/home":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><title>YouTube</title><script>ytcfg.set({})</script></html>`)
		default:
			w.WriteHeader(403)
		}
	}))
	defer server.Close()
	c := server.Client()
	for _, p := range []struct {
		primary, fallback string
		code, good        int
	}{{"/204", "/bad", 204, 2}, {"/bad204", "/home", 200, 2}, {"/bad204", "/bad", 403, 1}} {
		r := probePair(context.Background(), c, server.URL+"/gemini", server.URL+p.primary, server.URL+p.fallback)
		if r.good != p.good || r.youtube.code != p.code || r.gemini.code != 403 {
			t.Fatal(r)
		}
	}
}

// Regression fixtures use only local test profiles; a good keyless result is not operator trust.
func recoverFixture(t *testing.T, count int) *poolApp {
	t.Helper()
	a := fakeApp(t)
	s := poolState{Auto: true, Enabled: true, Strict: true, Trust: map[string]string{}, Groups: []group{{ID: "g"}}}
	for i := 0; i < count; i++ {
		raw := rawNode(i)
		s.Groups[0].Nodes = append(s.Groups[0].Nodes, raw)
		s.Trust[nodeID(raw)] = "confirmed"
	}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.halt)
	return a
}
func timeoutPair() latency {
	return latency{gemini: probeResult{result: "таймаут"}, youtube: probeResult{result: "таймаут"}}
}
func slowContext(ctx context.Context) bool {
	d, ok := ctx.Deadline()
	return ok && time.Until(d) > attemptDeadline
}

func TestRecoveryColdAfterSlowTLS(t *testing.T) {
	a := recoverFixture(t, 2)
	slow := 0
	fast := 0
	a.fastProbe = func(ctx context.Context, i int, _ string) latency {
		if a.router.selected.Load() != 0 {
			t.Fatal("data opened before fresh 2/2")
		}
		if !slowContext(ctx) {
			fast++
			return timeoutPair()
		}
		slow++
		d, _ := ctx.Deadline()
		if time.Until(d) > rescueDeadline || time.Until(d) < 4*time.Second {
			t.Fatal("unexpected rescue budget")
		}
		return latency{good: 2, ms: 2400}
	}
	a.fastCycle()
	if slow != 1 || fast != 2 || a.active < 0 {
		t.Fatal("slow recovery", slow, fast, a.active)
	}
}

func TestRecoveryConfirmedGraceAndHardFailure(t *testing.T) {
	a := recoverFixture(t, 2)
	a.fastProbe = func(_ context.Context, i int, _ string) latency { return latency{good: 2, ms: int64(i + 1)} }
	a.fastCycle()
	if a.active != 0 {
		t.Fatal("fixture")
	}
	slow := 0
	a.fastProbe = func(ctx context.Context, i int, _ string) latency {
		if a.router.selected.Load() != 1 {
			t.Fatal("single timeout interrupted known working route")
		}
		if !slowContext(ctx) {
			return timeoutPair()
		}
		slow++
		if i != 0 {
			t.Fatal("wrong grace target")
		}
		return latency{good: 2, ms: 2200}
	}
	a.fastCycle()
	if a.active != 0 || slow != 1 {
		t.Fatal(a.active, slow)
	}
	// Denial, even with working YouTube, must immediately close the data route;
	// a successful speed test on an unconfirmed candidate cannot change this.
	a.s.Trust[a.nodes[1].ID] = "rejected"
	a.clock = func() time.Time { return time.Now().Add(31 * time.Second) }
	a.fastProbe = func(ctx context.Context, i int, _ string) latency {
		if slowContext(ctx) || i != 0 {
			t.Fatal("tried denied or untrusted route")
		}
		return latency{good: 1, gemini: probeResult{code: 403, result: "региональный отказ"}, youtube: probeResult{ok: true, code: 204}}
	}
	a.fastCycle()
	if a.active != -1 || a.router.selected.Load() != 0 {
		t.Fatal("explicit denial left route open")
	}
}
func TestRecoveryNeedsTwoAndRegardsStop(t *testing.T) {
	for _, stop := range []bool{false, true} {
		a := recoverFixture(t, 1)
		a.fastProbe = func(_ context.Context, i int, _ string) latency { return latency{good: 2, ms: 5} }
		a.fastCycle()
		a.fastProbe = func(ctx context.Context, i int, _ string) latency {
			if !slowContext(ctx) {
				return timeoutPair()
			}
			if stop {
				a.panel("stop", "", "")
				return latency{good: 2, ms: 1}
			}
			return latency{good: 1, gemini: probeResult{result: "таймаут"}, youtube: probeResult{ok: true, code: 204}}
		}
		a.fastCycle()
		if a.active != -1 || (a.router != nil && a.router.selected.Load() != 0) {
			t.Fatal("stale or partial validation re-opened data")
		}
	}
}
func TestRecoveryRoundRobinAndRateLimit(t *testing.T) {
	a := recoverFixture(t, 3)
	now := time.Now()
	a.clock = func() time.Time { return now }
	a.s.Trust[a.nodes[0].ID] = "rejected"
	slow := []int{}
	a.fastProbe = func(ctx context.Context, i int, _ string) latency {
		if i == 0 {
			t.Fatal("probed rejected node")
		}
		if slowContext(ctx) {
			slow = append(slow, i)
			if i == 2 {
				return latency{good: 2, ms: 2800}
			}
		}
		return timeoutPair()
	}
	a.fastCycle()
	if a.active >= 0 || len(slow) != 1 {
		t.Fatal(a.active, slow)
	}
	now = now.Add(5 * time.Second)
	a.fastCycle()
	if len(slow) != 1 {
		t.Fatal("rescue flood")
	}
	now = now.Add(6 * time.Second)
	a.fastCycle()
	if a.active != 2 || fmt.Sprint(slow) != "[1 2]" {
		t.Fatal("no rotation", a.active, slow)
	}
}

func TestRecoveryLinkRevalidatesAndResolvesOnce(t *testing.T) {
	a := recoverFixture(t, 2)
	now := time.Now()
	a.clock = func() time.Time { return now }
	online := true
	a.online = func() bool { return online }
	original := a.router
	starts := 0
	a.starter = func(nodes []candidate, main, probe string) (*core.Instance, *poolRouter, error) {
		starts++
		if original.selected.Load() != 0 {
			t.Fatal("old data path still open")
		}
		return nil, &poolRouter{}, nil
	}
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		if starts != 0 && a.active != -1 {
			t.Fatal("opened before fresh results")
		}
		return latency{good: 2, ms: int64(i + 1)}
	}
	a.fastCycle()
	if a.active != 0 {
		t.Fatal("fixture")
	}
	pw := a.s.Password
	a.health[1].retry = now.Add(30 * time.Second)
	a.nextRescue = now.Add(time.Hour)
	online = false
	a.fastCycle()
	if !a.linkDown || a.active >= 0 || original.selected.Load() != 0 || len(a.s.Verified) > 0 || len(a.fastMetrics) > 0 || !a.health[1].retry.IsZero() {
		t.Fatal("stale link state retained")
	}
	online = true
	a.fastCycle()
	if starts != 1 || a.active != 0 || a.s.Password != pw || len(a.s.Trust) != 2 || a.linkDown {
		t.Fatal(starts, a.active, "configuration lost")
	}
	online = false
	a.fastCycle()
	online = true
	now = now.Add(2 * time.Second)
	a.fastCycle()
	if starts != 1 || a.active >= 0 {
		t.Fatal("flap rebind/selected too soon")
	}
	now = now.Add(10 * time.Second)
	a.fastCycle()
	if starts != 2 || a.active != 0 {
		t.Fatal(starts, a.active)
	}
}
func TestRecoveryActualDelayedHTTPSAndBadCert(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(2150 * time.Millisecond):
		}
		if r.URL.Path == "/g" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"models":[]}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	run := func(budget time.Duration, client *http.Client) latency {
		return probePairWithin(context.Background(), budget, client, server.URL+"/g", server.URL+"/y", server.URL+"/fallback")
	}
	if v := run(attemptDeadline, server.Client()); v.good != 0 {
		t.Fatal("2s unexpectedly accepted", v)
	}
	if v := run(rescueDeadline, server.Client()); v.good != 2 {
		t.Fatal("extended HTTPS proof failed", v)
	}
	if v := run(rescueDeadline, &http.Client{}); v.good != 0 {
		t.Fatal("untrusted TLS cert accepted")
	}
}

func TestRecoveryCertificateFailureOnActive(t *testing.T) {
	a := recoverFixture(t, 1)
	a.fastProbe = func(context.Context, int, string) latency { return latency{good: 2, ms: 25} }
	a.fastCycle()
	bad := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer bad.Close()
	_, err := (&http.Client{}).Get(bad.URL)
	if err == nil {
		t.Fatal("untrusted cert accepted")
	}
	failure := probeError(context.Background(), err)
	if failure != "сертификат TLS отклонён" {
		t.Fatal("certificate status not distinguished", failure)
	}
	a.fastProbe = func(ctx context.Context, _ int, _ string) latency {
		if slowContext(ctx) {
			t.Fatal("certificate refusal retried as latency")
		}
		return latency{good: 1, gemini: probeResult{result: failure}, youtube: probeResult{ok: true, code: 204}}
	}
	a.fastCycle()
	if a.active >= 0 || a.router.selected.Load() != 0 {
		t.Fatal("active route remained after invalid certificate")
	}
}

// Exercise the speaker's actual framed API and scheduler, not just fastCycle.
// Only the local link, engine, and upstream transport are replaced with fixtures.
func TestRecoveryThroughPanelAndWatchdog(t *testing.T) {
	a := fakeApp(t)
	var up atomic.Bool
	up.Store(true)
	a.online = up.Load
	raw := rawNode(0)
	id := nodeID(raw)
	a.s = poolState{Auto: true, Strict: true, Enabled: true, Password: strings.Repeat("x", 32), Trust: map[string]string{id: "confirmed"}, Groups: []group{{ID: "g", Nodes: []string{raw}}}, RankedAt: time.Now().Unix(), Ranking: []rankedNode{{ID: id, OK: true, TCPms: 10}}}
	var rescueRuns, starts atomic.Int32
	a.starter = func([]candidate, string, string) (*core.Instance, *poolRouter, error) {
		starts.Add(1)
		return nil, &poolRouter{}, nil
	}
	a.tcpMeasure = func(context.Context, profile) tcpResult { return tcpResult{ok: true, ms: 10} }
	a.fastProbe = func(ctx context.Context, _ int, _ string) latency {
		if slowContext(ctx) {
			rescueRuns.Add(1)
			return latency{good: 2, ms: 2100, gemini: probeResult{ok: true, code: 200, result: "модели"}, youtube: probeResult{ok: true, code: 204, result: "generate_204"}}
		}
		return timeoutPair()
	}
	input, send := io.Pipe()
	recv, output := io.Pipe()
	done := make(chan error, 1)
	go func() { e := runPool(input, output, a); output.Close(); done <- e }()
	defer func() {
		send.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("API did not stop")
		}
		recv.Close()
	}()
	rpc := func(v obj) string {
		t.Helper()
		if e := writeFrame(send, v); e != nil {
			t.Fatal(e)
		}
		b, e := readFrame(recv)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	rpc(obj{"method": "init", "params": obj{"api": 1}})
	status := func() string { return rpc(obj{"method": "panel.action", "params": obj{"action": "status"}}) }
	wait := func(needle string) {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		last := ""
		for time.Now().Before(end) {
			last = status()
			if strings.Contains(last, needle) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("expected %q in panel, got %q", needle, last)
	}
	wait("Активный " + id[:8])
	before := starts.Load()
	up.Store(false)
	wait("Нет локальной IPv4")
	if strings.Contains(status(), "Активный "+id[:8]) {
		t.Fatal("data path still available")
	}
	up.Store(true)
	wait("Активный " + id[:8])
	if starts.Load() <= before || rescueRuns.Load() < 2 {
		t.Fatal("missing fresh engine/proof on restored link", starts.Load(), rescueRuns.Load())
	}
	rpc(obj{"method": "panel.action", "params": obj{"action": "stop"}})
	if strings.Contains(status(), "Активный "+id[:8]) {
		t.Fatal("explicit Stop not respected")
	}
}
