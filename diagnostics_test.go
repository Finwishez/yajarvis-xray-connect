package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitDiag(t *testing.T, a *poolApp) {
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		running := a.diag.running
		a.mu.Unlock()
		if !running {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("diagnostic did not finish")
}
func TestDiagnosticsAllPages(t *testing.T) {
	a := fakeApp(t)
	var rows []string
	for i := 0; i < 128; i++ {
		rows = append(rows, rawNode(i))
	}
	s := poolState{Auto: true, Enabled: true, Groups: []group{{ID: "source1", Nodes: rows}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	a.observe(0, 2, now)
	a.observe(0, 2, now)
	var workers, peak, checked atomic.Int32
	a.tcpMeasure = func(ctx context.Context, p profile) tcpResult {
		n := workers.Add(1)
		defer workers.Add(-1)
		for x := peak.Load(); n > x && !peak.CompareAndSwap(x, n); x = peak.Load() {
		}
		checked.Add(1)
		time.Sleep(time.Millisecond)
		return tcpResult{ok: true, ms: 17, at: time.Now()}
	}
	response := a.panel("ping-nodes", "group", "all")
	if !strings.Contains(fmt.Sprint(response), "128") {
		t.Fatal(response)
	}
	waitDiag(t, a)
	if checked.Load() != 128 || peak.Load() > 2 || a.diag.done != 128 {
		t.Fatal("bounded coverage", checked.Load(), peak.Load(), a.diag.done)
	}
	if a.active != 0 {
		t.Fatal("diagnostic changed active route")
	}
	out := a.panel("list", "group", "source1")
	for page := 0; page < 6; page++ {
		opts := out["prompt"].(obj)["options"].([]obj)
		if len(opts) > 26 {
			t.Fatal("too many options")
		}
		if !strings.Contains(fmt.Sprint(opts), "TCP 17 мс") {
			t.Fatal("missing latency")
		}
		for _, o := range opts {
			if len([]rune(o["label"].(string))) > 120 {
				t.Fatal("label limit")
			}
		}
		if page < 5 {
			out = a.panel("list", "node", fmt.Sprintf("page:source1:%d", page+1))
		}
	}
	if v := a.panel("list", "node", "page:source1:99999"); v["message"] == nil {
		t.Fatal("bad page accepted")
	}
	a.halt()
}
func TestServiceDiagnostic(t *testing.T) {
	a := fakeApp(t)
	s := poolState{Auto: true, Enabled: true, Groups: []group{{ID: "g", Nodes: []string{rawNode(0), rawNode(1)}}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(fmt.Sprint(a.panel("ping-services", "", "")), "Нет подтверждённого") {
		t.Fatal("unconfirmed path")
	}
	now := time.Now()
	a.observe(0, 2, now)
	a.observe(0, 2, now)
	a.serviceMeasure = func(ctx context.Context, i int, password string) []serviceResult {
		if i != 0 || password != a.probePass {
			t.Error("not selected probe route")
		}
		return []serviceResult{{"Gemini", 120, 403, time.Now()}, {"YouTube", 150, 200, time.Now()}}
	}
	a.panel("ping-services", "", "")
	waitDiag(t, a)
	msg := a.serviceSummary()
	if !strings.Contains(msg, "HTTP 403") || !strings.Contains(msg, "без API-ключей") {
		t.Fatal(msg)
	}
	a.choose(1)
	if !strings.Contains(a.serviceSummary(), "Маршрут изменился") {
		t.Fatal("stale service result")
	}
	a.halt()
}
func TestDiagnosticCancellation(t *testing.T) {
	a := fakeApp(t)
	s := poolState{Auto: true, Enabled: true, Groups: []group{{ID: "g", Nodes: []string{rawNode(0), rawNode(1)}}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	done := make(chan struct{}, 2)
	a.tcpMeasure = func(ctx context.Context, _ profile) tcpResult {
		done <- struct{}{}
		<-ctx.Done()
		return tcpResult{at: time.Now()}
	}
	a.panel("ping-nodes", "group", "all")
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("did not start")
	}
	a.panel("cancel-check", "", "")
	waitDiag(t, a)
	if a.diag.done > 0 || a.diag.running {
		t.Fatal("cancelled results merged")
	}
	a.halt()
}
func TestManualPreferenceNoHoldDown(t *testing.T) {
	a := fakeApp(t)
	s := poolState{Auto: true, Enabled: true, Groups: []group{{ID: "g", Nodes: []string{rawNode(0), rawNode(1), rawNode(2)}}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	a.clock = func() time.Time { return now }
	a.observe(0, 2, now)
	a.observe(0, 2, now)
	a.observe(1, 2, now)
	a.observe(1, 2, now)
	router := a.router
	reply := a.panel("prefer", "node", nodeID(rawNode(1)))
	if a.active != 1 || a.router != router || !strings.Contains(fmt.Sprint(reply), "сразу") {
		t.Fatal("verified manual route did not switch immediately", reply, a.active)
	}
	a.panel("prefer", "node", nodeID(rawNode(2)))
	if a.active != 1 || a.router != router || !strings.Contains(a.preferenceStatus(), "не проверен") {
		t.Fatal("unconfirmed manual selection disrupted route")
	}
	a.observe(2, 0, now)
	if !strings.Contains(a.preferenceStatus(), "0/2") {
		t.Fatal(a.preferenceStatus())
	}
	a.observe(2, 1, now)
	if !strings.Contains(a.preferenceStatus(), "1/2") {
		t.Fatal(a.preferenceStatus())
	}
	a.observe(2, 2, now)
	if a.active != 1 {
		t.Fatal("single pass forced switch")
	}
	a.observe(2, 2, now)
	if a.active != 2 || a.manualPreferred != "" || !strings.Contains(a.preferenceStatus(), "активен") {
		t.Fatal("manual route held unnecessarily")
	}
	a.halt()
}
