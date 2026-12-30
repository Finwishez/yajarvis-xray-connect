package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestStrictApprovedOnly(t *testing.T) {
	a := fakeApp(t)
	defer a.halt()
	rows := []string{rawNode(0), rawNode(1), rawNode(2)}
	s := poolState{Strict: true, Auto: true, Enabled: true, Groups: []group{{ID: "g", Nodes: rows}}, Trust: map[string]string{nodeID(rows[0]): "confirmed", nodeID(rows[1]): "confirmed"}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	if len(a.nodes) != 2 {
		t.Fatal("unreviewed candidate admitted")
	}
	rank := rankProfiles(context.Background(), s, func(_ context.Context, p profile) tcpResult { return tcpResult{ok: true, ms: 10} }, func() bool { return true })
	if len(rank) != 2 {
		t.Fatal("rank contains untrusted node")
	}
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		if a.nodes[i].ID == nodeID(rows[2]) {
			t.Fatal("unreviewed node probed")
		}
		return latency{good: 2, ms: int64(100 + i*10)}
	}
	a.fastCycle()
	if a.active < 0 || a.nodes[a.active].ID != nodeID(rows[0]) {
		t.Fatal("wrong first route")
	}
	a.fastProbe = func(_ context.Context, i int, _ string) latency {
		if a.nodes[i].ID == nodeID(rows[0]) {
			return latency{}
		}
		return latency{good: 2, ms: 70}
	}
	a.fastCycle()
	if a.active < 0 || a.nodes[a.active].ID != nodeID(rows[1]) {
		t.Fatal("wrong reserve")
	}
	p, e := readPool(a.path)
	if e != nil || !p.Strict || p.Trust[nodeID(rows[0])] != "confirmed" {
		t.Fatal("trust not saved")
	}
	p.Trust[nodeID(rows[2])] = "rejected"
	n, e := p.nodes()
	if e != nil || len(n) != 2 {
		t.Fatal("rejected admitted")
	}
	a.fastProbe = func(context.Context, int, string) latency { return latency{} }
	a.fastCycle()
	if a.active >= 0 || a.router.selected.Load() != 0 {
		t.Fatal("no fail closed")
	}
}
func TestExplicitAttestationAndReject(t *testing.T) {
	a := fakeApp(t)
	defer a.halt()
	rows := []string{rawNode(0), rawNode(1), rawNode(2)}
	s := poolState{Strict: true, Enabled: true, Groups: []group{{ID: "g", Nodes: rows}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	a.choose(0)
	a.panel("auto", "set", "confirm")
	if a.trustPending == "" {
		t.Fatal("missing explicit prompt")
	}
	value := a.trustPending
	a.choose(1)
	a.panel("auto", "attest", value)
	if len(a.s.Trust) != 0 {
		t.Fatal("attested different route")
	}
	a.choose(0)
	a.panel("auto", "set", "confirm")
	a.panel("auto", "attest", a.trustPending)
	if a.s.Trust[nodeID(rows[0])] != "confirmed" {
		t.Fatal("not confirmed")
	}
	a.choose(1)
	a.panel("auto", "set", "confirm")
	a.panel("auto", "attest", a.trustPending)
	a.choose(2)
	a.panel("auto", "set", "reject")
	a.panel("auto", "attest", a.trustPending)
	if a.s.Trust[nodeID(rows[2])] != "rejected" || a.active != -1 || !a.s.Auto || !a.s.Strict {
		t.Fatal("reject did not close")
	}
	n, e := a.s.nodes()
	if e != nil || len(n) != 2 {
		t.Fatal("bad filtered list")
	}
	p, e := readPool(a.path)
	if e != nil || p.Trust[nodeID(rows[2])] != "rejected" {
		t.Fatal("rejected not persisted")
	}
}
func TestLegacyTrustMigration(t *testing.T) {
	a := fakeApp(t)
	s := poolState{Password: strings.Repeat("q", 32), Auto: true, Enabled: true, Groups: []group{{ID: "g", Nodes: []string{rawNode(0)}}}, Verified: []verifiedMetric{{ID: nodeID(rawNode(0)), MS: 20, At: time.Now().Unix()}}}
	if e := writePool(a.path, s); e != nil {
		t.Fatal(e)
	}
	p, e := readPool(a.path)
	if e != nil || !p.Strict || len(p.Verified) > 0 || len(p.Trust) > 0 {
		t.Fatal("unsafe migration")
	}
	n, _ := p.nodes()
	if len(n) != 0 {
		t.Fatal("legacy keyless became trust")
	}
	s.Auto = false
	s.Preferred = nodeID(rawNode(0))
	if e := writePool(a.path, s); e != nil {
		t.Fatal(e)
	}
	p, e = readPool(a.path)
	if e != nil || p.Auto || p.Preferred != s.Preferred {
		t.Fatal("manual preference lost")
	}
}
func TestCardMessageBounds(t *testing.T) {
	a := fakeApp(t)
	defer a.halt()
	rows := []string{}
	for i := 0; i < 8; i++ {
		rows = append(rows, rawNode(i))
	}
	s := poolState{Strict: true, Enabled: true, Groups: []group{{ID: "g", Nodes: rows}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	for _, n := range a.nodes {
		a.recordProbeReport(n.ID, latency{at: a.clock(), gemini: probeResult{code: 403, result: "API доступен; keyless ACCESS_DENIED"}, youtube: probeResult{code: 204, result: "generate_204"}})
	}
	a.choose(0)
	for _, r := range []obj{a.panel("status", "", ""), a.panel("diagnostics", "", ""), a.panel("diagnostics", "page", "1"), msg(strings.Repeat("я", 900))} {
		m := fmt.Sprint(r["message"])
		if len([]rune(m)) > 500 {
			t.Fatal("core rejects", len([]rune(m)))
		}
	}
}
