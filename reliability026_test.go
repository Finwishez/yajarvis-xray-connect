// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A seven-reserve pool at the normal idle observation interval must not
// permanently pin the first route just because there are other reserves.
func TestFullPoolStandbyConvergence(t *testing.T) {
	a := recoverFixture(t, maxNodes)
	now := time.Unix(1_800_000_000, 0)
	a.clock = func() time.Time { return now }
	calls := make([]int, maxNodes)
	observed := make([]int, maxNodes)
	best := maxNodes - 1
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		calls[i]++
		ms := int64(800 + i*10)
		if calls[i] > 1 && i == best {
			ms = 100
		}
		if a.active >= 0 && i != a.active {
			observed[i]++
		}
		return latency{good: 2, ms: ms}
	}
	a.fastCycle()
	if a.active != 0 {
		t.Fatal("cold baseline", a.active)
	}
	for i := 0; i < 42; i++ {
		now = now.Add(31 * time.Second)
		a.fastCycle()
		if a.active == best {
			if observed[best] < 3 {
				t.Fatal("switched after too few independent samples", observed)
			}
			return
		}
	}
	t.Fatalf("fastest confirmed reserve never selected: active=%d samples=%v streak=%d", a.active, observed, a.fastMetrics[a.nodes[best].ID].streak)
}

func TestFastHandshakeUsesRemainingBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("real time TLS handshake")
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gemini" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"models":[]}`)
		} else {
			w.WriteHeader(204)
		}
	}))
	s.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) { time.Sleep(1650 * time.Millisecond); return nil, nil }}
	s.StartTLS()
	defer s.Close()
	d := &net.Dialer{}
	tr := probeTransport(d.DialContext, attemptDeadline)
	tr.TLSClientConfig = s.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	defer tr.CloseIdleConnections()
	start := time.Now()
	v := probePairWithin(context.Background(), attemptDeadline, &http.Client{Transport: tr}, s.URL+"/gemini", s.URL+"/youtube", s.URL+"/fallback")
	if v.good != 2 {
		t.Fatalf("healthy TLS handshakes within 2s were rejected in %v: %+v", time.Since(start), v)
	}
}

type lateRoundTrip func(*http.Request) (*http.Response, error)

func (f lateRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDeadlineDoesNotReportZeroMilliseconds(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	c := &http.Client{Transport: lateRoundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		<-release
		return nil, r.Context().Err()
	})}
	v := probePairWithin(context.Background(), 35*time.Millisecond, c, "https://g.example", "https://y.example")
	if v.good != 0 || !v.doubleTimeout() || v.gemini.ms < 25 || v.youtube.ms < 25 {
		t.Fatalf("deadline measurement not preserved: %+v", v)
	}
	a := recoverFixture(t, 1)
	id := a.nodes[0].ID
	a.recordProbeReport(id, v)
	if strings.Contains(a.probeReport(id), "(0мс)") {
		t.Fatal("misleading panel timeout")
	}
}
