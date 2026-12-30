package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	rserver "github.com/xtls/reality"
	"github.com/xtls/xray-core/app/proxyman"
	xn "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/proxy/freedom"
	"github.com/xtls/xray-core/proxy/vless"
	vi "github.com/xtls/xray-core/proxy/vless/inbound"
	"github.com/xtls/xray-core/transport/internet/reality"
	"golang.org/x/net/proxy"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func fakeApp(t *testing.T) *poolApp {
	a := newPool(filepath.Join(t.TempDir(), "pool.json"))
	a.starter = func([]candidate, string, string) (*core.Instance, *poolRouter, error) { return nil, &poolRouter{}, nil }
	a.online = func() bool { return true }
	return a
}
func rawNode(i int) string {
	return strings.Replace(fixture(), "proxy.example.org", fmt.Sprintf("node%d.example.org", i), 1)
}
func TestPolicy(t *testing.T) {
	a := fakeApp(t)
	s := poolState{Auto: true, Enabled: true, Groups: []group{{ID: "primary", Nodes: []string{rawNode(0)}}, {ID: "reserve", Nodes: []string{rawNode(1)}}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	a.clock = func() time.Time { return now }
	a.observe(0, 2, now)
	if a.active >= 0 {
		t.Fatal("single probe accepted")
	}
	a.observe(0, 2, now)
	if a.active != 0 {
		t.Fatal("primary failed to activate")
	}
	a.observe(1, 2, now)
	a.observe(1, 2, now)
	a.observe(0, 0, now)
	a.observe(0, 0, now)
	if a.active != 0 {
		t.Fatal("switched too soon")
	}
	a.observe(0, 0, now)
	if a.active != 1 {
		t.Fatal("did not fail over")
	}
	a.observe(0, 2, now)
	a.observe(0, 2, now)
	a.observe(0, 2, now)
	if a.active != 1 {
		t.Fatal("premature failback")
	}
	now = now.Add(6 * time.Minute)
	a.observe(0, 2, now)
	if a.active != 0 {
		t.Fatal("primary not recovered")
	}
	for i := 0; i < 3; i++ {
		a.observe(1, 0, now)
		a.observe(0, 0, now)
	}
	if a.active != -1 || a.router.selected.Load() != 0 {
		t.Fatal("did not fail closed")
	}
	a.online = func() bool { return false }
	a.cycle()
	if !strings.Contains(a.status, "IPv4") || a.active != -1 {
		t.Fatal("offline handling")
	}
	p, e := readPool(a.path)
	if e != nil || p.Password != a.s.Password || !p.Enabled {
		t.Fatal("persist")
	}
	a.halt()
}
func TestPoolSources(t *testing.T) {
	a := fakeApp(t)
	s := poolState{Auto: true, Enabled: true, Groups: []group{{ID: "primary", Nodes: []string{rawNode(0)}}}}
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	a.observe(0, 2, now)
	a.observe(0, 2, now)
	router := a.router
	ps := a.s.Password
	s = clonePool(a.s)
	s.Groups = append(s.Groups, group{ID: "bad", Source: "https://example.org/sub", Issue: "Не получены рабочие конфигурации"})
	if e := a.apply(s); e != nil {
		t.Fatal(e)
	}
	if a.router != router || a.active != 0 || a.s.Password != ps {
		t.Fatal("bad subscription disrupted active")
	}
	for i := 1; i < 32; i++ {
		s.Groups[0].Nodes = append(s.Groups[0].Nodes, rawNode(i))
	}
	s.Preferred = nodeID(rawNode(31))
	all, e := s.allNodes()
	if e != nil || len(all) != 32 {
		t.Fatal("full subscription loss")
	}
	n, e := s.nodes()
	if e != nil || len(n) != 8 || n[0].ID != s.Preferred {
		t.Fatal("pool selection")
	}
	a.halt()
	stat, _ := os.Stat(a.path)
	if stat.Mode().Perm() != 0600 {
		t.Fatal("secret permissions")
	}
}
func TestPoolRPC(t *testing.T) {
	a := fakeApp(t)
	var in, out bytes.Buffer
	for _, r := range []obj{{"method": "init", "params": obj{"api": 1}}, {"method": "panel.action", "params": obj{"action": "import"}}, {"method": "panel.action", "params": obj{"action": "status"}}, {"method": "panel.action", "params": obj{"action": "list"}}, {"method": "shutdown"}} {
		writeFrame(&in, r)
	}
	if e := runPool(&in, &out, a); e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"\"api\":1", "password", "Источники", "Нет источников"} {
		b, e := readFrame(&out)
		if e != nil || !bytes.Contains(b, []byte(want)) {
			t.Fatal(want, string(b), e)
		}
	}
}
func createLocalServer(t *testing.T, i int) (candidate, *core.Instance, func()) {
	t.Helper()
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "front") }))
	front.EnableHTTP2 = true
	front.StartTLS()
	var keys []string
	for _, s := range []string{" 0", " 1", " 2"} {
		k := front.Listener.Addr().String() + " front.example.org" + s
		rserver.GlobalPostHandshakeRecordsLens.Store(k, []int{})
		keys = append(keys, k)
	}
	key, e := ecdh.X25519().GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	raw := base + base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()) + "&sid=aabb&type=grpc&serviceName=pooltest"
	raw = strings.Replace(raw, "fp=chrome", "fp=firefox", 1) + "&support-x25519mlkem768=true"
	raw = strings.Replace(raw, "c6f1540c-e385-45b0-878a-083d82ca09c6", fmt.Sprintf("c6f1540c-e385-45b0-878a-%012d", i+1), 1)
	p, e := parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	p.Host = "127.0.0.1"
	p.Port = freePort(t)
	cfg := build(p, "unused", p.Port)
	sender, _ := cfg.Outbound[0].SenderSettings.GetInstance()
	stream := sender.(*proxyman.SenderConfig).StreamSettings
	rs := serial.ToTypedMessage(&reality.Config{PrivateKey: key.Bytes(), Dest: front.Listener.Addr().String(), Type: "tcp", ServerNames: []string{p.Q.Get("sni")}, ShortIds: [][]byte{{0xaa, 0xbb, 0, 0, 0, 0, 0, 0}}})
	stream.SecuritySettings = []*serial.TypedMessage{rs}
	stream.SecurityType = rs.Type
	cfg.Inbound = []*core.InboundHandlerConfig{{ReceiverSettings: serial.ToTypedMessage(&proxyman.ReceiverConfig{Listen: xn.NewIPOrDomain(xn.ParseAddress("127.0.0.1")), PortList: &xn.PortList{Range: []*xn.PortRange{{From: p.Port, To: p.Port}}}, StreamSettings: stream}), ProxySettings: serial.ToTypedMessage(&vi.Config{Decryption: "none", Clients: []*protocol.User{{Account: serial.ToTypedMessage(&vless.Account{Id: p.ID})}}})}}
	cfg.Outbound = []*core.OutboundHandlerConfig{{ProxySettings: serial.ToTypedMessage(&freedom.Config{})}}
	srv, e := core.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	if e = srv.Start(); e != nil {
		t.Fatal(e)
	}
	return candidate{nodeID(raw), raw, p}, srv, func() {
		srv.Close()
		front.Close()
		for _, k := range keys {
			rserver.GlobalPostHandshakeRecordsLens.Delete(k)
		}
	}
}
func getVia(ctx context.Context, p int, password, target string) bool {
	dial, e := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", p), &proxy.Auth{User: "jarvis", Password: password}, &net.Dialer{Timeout: time.Second})
	if e != nil {
		return false
	}
	tr := &http.Transport{DialContext: dial.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
	if e != nil {
		return false
	}
	resp, e := c.Do(req)
	if e != nil {
		return false
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(resp.Body)
	return e == nil && string(b) == "through-pool"
}
func TestPoolRealRoute(t *testing.T) {
	n0, s0, close0 := createLocalServer(t, 0)
	defer close0()
	n1, _, close1 := createLocalServer(t, 1)
	defer close1()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "through-pool") }))
	defer echo.Close()
	cfg := makePoolConfig([]candidate{n0, n1}, "main-password", "probe-password")
	svc, e := core.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	if e = svc.Start(); e != nil {
		t.Fatal(e)
	}
	r, ok := svc.GetFeature(routing.RouterType()).(*poolRouter)
	if !ok {
		t.Fatal("router absent")
	}
	ctx := context.Background()
	if getVia(ctx, port, "main-password", echo.URL) {
		t.Fatal("unconfirmed route leaked")
	}
	for i := 0; i < 2; i++ {
		if !getVia(ctx, probePort+i, "probe-password", echo.URL) {
			t.Fatal("probe route failed", i)
		}
		if getVia(ctx, probePort+i, "main-password", echo.URL) {
			t.Fatal("probe password exposed")
		}
	}
	r.selected.Store(1)
	if !getVia(ctx, port, "main-password", echo.URL) {
		t.Fatal("primary unavailable")
	}
	s0.Close()
	r.selected.Store(2)
	var wg sync.WaitGroup
	results := make(chan bool, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- getVia(ctx, port, "main-password", echo.URL) }()
	}
	wg.Wait()
	close(results)
	for good := range results {
		if !good {
			t.Fatal("reserve concurrent request failed")
		}
	}
	r.selected.Store(0)
	if getVia(ctx, port, "main-password", echo.URL) {
		t.Fatal("failed closed route leaked")
	}
}
func TestPoolMigration(t *testing.T) {
	dir := t.TempDir()
	old := saved{rawNode(0), strings.Repeat("q", 32), true}
	if e := stateFile(filepath.Join(dir, "profile.json"), old); e != nil {
		t.Fatal(e)
	}
	a := newPool(filepath.Join(dir, "pool.json"))
	if a.s.Password != old.Password || len(a.s.Groups) != 1 {
		t.Fatal("migration")
	}
	a.starter = func([]candidate, string, string) (*core.Instance, *poolRouter, error) { return nil, &poolRouter{}, nil }
	if e := a.apply(a.s); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "profile.json"))
	if e != nil {
		t.Fatal(e)
	}
	var got saved
	json.Unmarshal(b, &got)
	if got != old {
		t.Fatal("old rollback profile modified")
	}
	p, e := readPool(a.path)
	if e != nil || p.Password != old.Password {
		t.Fatal("persist")
	}
	a.halt()
}
func TestHWID(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "device-identity.json")
	id, e := deviceID(p)
	if e != nil || len(id) != 32 {
		t.Fatal("identity creation")
	}
	id2, e := deviceID(p)
	if e != nil || id != id2 {
		t.Fatal("identity rotated")
	}
	st, e := os.Stat(p)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("identity permissions")
	}
	n := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if r.Header.Get("User-Agent") != "XrayConnect/0.2.0-beta" {
			t.Error("UA impersonation or missing")
		}
		if r.URL.Path == "/limit" {
			w.Header().Set("x-hwid-max-devices-reached", "true")
			w.WriteHeader(404)
			return
		}
		if r.Header.Get("x-hwid") == "" {
			w.Header().Set("x-hwid-not-supported", "true")
			w.WriteHeader(200)
			fmt.Fprint(w, "vless://dummy@0.0.0.0:1")
			return
		}
		if r.Header.Get("x-hwid") != id || r.Header.Get("x-device-os") != "Linux" {
			t.Error("incorrect registration identity")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://example.invalid/never", 302)
			return
		}
		fmt.Fprint(w, fixture())
	}))
	defer server.Close()
	c := server.Client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx := context.Background()
	n = 0
	_, e = subscriptionRequest(ctx, c, server.URL, "")
	if e != errHWIDNeeded {
		t.Fatal("missing ID response", e)
	}
	body, e := subscriptionRequest(ctx, c, server.URL, id)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = entries(body); e != nil {
		t.Fatal(e)
	}
	if _, e = subscriptionRequest(ctx, c, server.URL+"/limit", id); e != errHWIDLimit {
		t.Fatal("limit not recognized")
	}
	if _, e = subscriptionRequest(ctx, c, server.URL+"/redirect", id); e == nil {
		t.Fatal("redirect accepted")
	}
	if n != 4 {
		t.Fatal("unexpected requests", n)
	}
	a := newPool(filepath.Join(dir, "pool.json"))
	a.panel("erase", "confirm", "УДАЛИТЬ")
	id3, e := deviceID(p)
	if e != nil || id3 != id {
		t.Fatal("erase rotated device ID")
	}
	os.WriteFile(p, []byte("broken"), 0600)
	if _, e = deviceID(p); e == nil {
		t.Fatal("corruption silently rotated")
	}
}
func TestLargeSubscription(t *testing.T) {
	var rows []string
	for i := 0; i < 58; i++ {
		rows = append(rows, rawNode(i))
	}
	rows = append(rows, "hysteria2://dummy@0.0.0.0:1")
	parsed, e := entries(strings.Join(rows, "\n"))
	if e != nil || len(parsed) != 58 {
		t.Fatal("full list", len(parsed), e)
	}
	s := poolState{Groups: []group{{ID: "large", Nodes: parsed}}, Preferred: nodeID(parsed[57])}
	all, e := s.allNodes()
	if e != nil || len(all) != 58 {
		t.Fatal("stored list")
	}
	nodes, e := s.nodes()
	if e != nil || len(nodes) != 8 || nodes[0].ID != s.Preferred {
		t.Fatal("preferred from large list")
	}
}
func TestPoolMemory(t *testing.T) {
	v := os.Getenv("XC_MEASURE_SLOTS")
	if v == "" {
		t.Skip("manual RSS comparison")
	}
	num := 1
	if v == "8" {
		num = 8
	}
	var nodes []candidate
	for i := 0; i < num; i++ {
		p, e := parse(rawNode(i))
		if e != nil {
			t.Fatal(e)
		}
		p.Host = "127.0.0.1"
		p.Port = uint32(28000 + i)
		nodes = append(nodes, candidate{nodeID(rawNode(i)), rawNode(i), p})
	}
	cfg := makePoolConfig(nodes, "main-password", "probe-password")
	svc, e := core.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer svc.Close()
	if e = svc.Start(); e != nil {
		t.Fatal(e)
	}
	time.Sleep(150 * time.Millisecond)
	b, e := os.ReadFile("/proc/self/status")
	if e != nil {
		t.Fatal(e)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") {
			t.Logf("slots=%d %s", num, l)
		}
	}
}
