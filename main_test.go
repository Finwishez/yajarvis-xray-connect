package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	rserver "github.com/xtls/reality"
	"github.com/xtls/xray-core/app/proxyman"
	xn "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/freedom"
	"github.com/xtls/xray-core/proxy/vless"
	vi "github.com/xtls/xray-core/proxy/vless/inbound"
	"github.com/xtls/xray-core/transport/internet/reality"
	"golang.org/x/net/proxy"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const base = "vless://c6f1540c-e385-45b0-878a-083d82ca09c6@proxy.example.org:443?security=reality&sni=front.example.org&fp=chrome&pbk="

func fixture() string {
	return base + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)) + "&sid=1234&type=grpc&serviceName=tunnel"
}
func TestImports(t *testing.T) {
	raw := fixture()
	for _, tt := range []string{"grpc", "tcp", "ws", "xhttp"} {
		if _, e := parse(strings.Replace(raw, "type=grpc", "type="+tt, 1)); e != nil {
			t.Fatal(tt, e)
		}
	}
	a, e := entries(base64.StdEncoding.EncodeToString([]byte(raw + "\n" + raw)))
	if e != nil || len(a) != 2 {
		t.Fatal(e)
	}
	for _, u := range []string{strings.Replace(raw, "proxy.example.org:443", "0.0.0.0:1", 1), strings.Replace(raw, "proxy.example.org", "127.0.0.1", 1), raw + "&allowInsecure=1", raw + "&security=tls", raw + "&evil=true", strings.Replace(raw, "pbk=", "pbk=!", 1)} {
		if _, e := parse(u); e == nil {
			t.Fatal("accepted invalid")
		}
	}
	for _, v := range []string{"::1", "100.64.10.1", "127.1.1.1", "fe80::1", "::ffff:192.168.42.17"} {
		if public(netip.MustParseAddr(v)) {
			t.Fatal("nonpublic accepted")
		}
	}
	_, e = entries("vless://dummy@0.0.0.0:1")
	if e != errDummy {
		t.Fatal(e)
	}
	if _, e = fetch(context.Background(), "http://example.org"); e == nil {
		t.Fatal("plaintext allowed")
	}
}
func TestPanel(t *testing.T) {
	a := newApp(filepath.Join(t.TempDir(), "config"))
	var in, out bytes.Buffer
	for _, r := range []obj{{"method": "init", "params": obj{"api": 1}}, {"method": "panel.action", "params": obj{"action": "import"}}, {"method": "panel.action", "params": obj{"action": "import", "step": "source", "value": "vless://dummy@0.0.0.0:1"}}, {"method": "panel.action", "params": obj{"action": "status"}}, {"method": "shutdown"}} {
		writeFrame(&in, r)
	}
	if e := run(&in, &out, a); e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"\"api\":1", "password", "заглушка", "Не настроен"} {
		b, e := readFrame(&out)
		if e != nil || !bytes.Contains(b, []byte(s)) {
			t.Fatal(s, string(b), e)
		}
	}
}
func TestSavedMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "profile.json")
	s := saved{fixture(), strings.Repeat("a", 32), false}
	if e := stateFile(p, s); e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0600 {
		t.Fatal(st.Mode())
	}
	a := newApp(p)
	if a.s.URI != s.URI || a.s.Enabled {
		t.Fatal("load")
	}
	a.action("erase", "confirm", "УДАЛИТЬ")
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func freePort(t *testing.T) uint32 {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return uint32(l.Addr().(*net.TCPAddr).Port)
}
func TestVLESSRealityRoundTrip(t *testing.T) {
	for _, transport := range []string{"grpc", "tcp", "ws", "xhttp"} {
		t.Run(transport, func(t *testing.T) {
			// All services, test credentials, keys and requests stay on this machine.
			front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "front") }))
			front.EnableHTTP2 = true
			front.StartTLS()
			defer front.Close()
			// The synthetic httptest front has an untrusted, local-only certificate.
			// Seed the upstream server's optional front record-length cache for this
			// fixture only. This avoids nondeterministic probing of that certificate;
			// authentication, hybrid TLS handshake and all data still run unmodified.
			for _, suffix := range []string{" 0", " 1", " 2"} {
				k := front.Listener.Addr().String() + " front.example.org" + suffix
				rserver.GlobalPostHandshakeRecordsLens.Store(k, []int{})
				defer rserver.GlobalPostHandshakeRecordsLens.Delete(k)
			}
			echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "through-vless") }))
			defer echo.Close()
			key, e := ecdh.X25519().GenerateKey(rand.Reader)
			if e != nil {
				t.Fatal(e)
			}
			sp, cp := freePort(t), freePort(t)
			raw := base + base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()) + "&sid=aabb&type=" + transport
			if transport == "grpc" {
				raw = strings.Replace(raw, "fp=chrome", "fp=firefox", 1) + "&serviceName=local&authority=&encryption=none&spx=%2F&support-x25519mlkem768=true"
			}
			p, e := parse(raw)
			if e != nil {
				t.Fatal(e)
			}
			p.Host = "127.0.0.1"
			p.Port = sp
			cc := build(p, "sample-only-key", cp)
			srvConf := build(p, "unused", sp)
			senderAny, _ := cc.Outbound[0].SenderSettings.GetInstance()
			stream := senderAny.(*proxyman.SenderConfig).StreamSettings
			rs := serial.ToTypedMessage(&reality.Config{PrivateKey: key.Bytes(), Dest: front.Listener.Addr().String(), Type: "tcp", ServerNames: []string{p.Q.Get("sni")}, ShortIds: [][]byte{{0xaa, 0xbb, 0, 0, 0, 0, 0, 0}}})
			stream.SecuritySettings = []*serial.TypedMessage{rs}
			stream.SecurityType = rs.Type
			srvConf.Inbound = []*core.InboundHandlerConfig{{ReceiverSettings: serial.ToTypedMessage(&proxyman.ReceiverConfig{Listen: xn.NewIPOrDomain(xn.ParseAddress("127.0.0.1")), PortList: &xn.PortList{Range: []*xn.PortRange{{From: sp, To: sp}}}, StreamSettings: stream}), ProxySettings: serial.ToTypedMessage(&vi.Config{Decryption: "none", Clients: []*protocol.User{{Account: serial.ToTypedMessage(&vless.Account{Id: p.ID})}}})}}
			srvConf.Outbound = []*core.OutboundHandlerConfig{{ProxySettings: serial.ToTypedMessage(&freedom.Config{})}}
			srv, e := core.New(srvConf)
			if e != nil {
				t.Fatal(e)
			}
			if e = srv.Start(); e != nil {
				t.Fatal(e)
			}
			defer srv.Close()
			cl, e := core.New(cc)
			if e != nil {
				t.Fatal(e)
			}
			if e = cl.Start(); e != nil {
				t.Fatal(e)
			}
			defer cl.Close()
			d, e := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", cp), &proxy.Auth{User: "jarvis", Password: "sample-only-key"}, proxy.Direct)
			if e != nil {
				t.Fatal(e)
			}
			tr := &http.Transport{DialContext: d.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
			defer tr.CloseIdleConnections()
			client := http.Client{Transport: tr, Timeout: 5 * time.Second}
			resp, e := client.Get(echo.URL)
			if e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(resp.Body)
			resp.Body.Close()
			if e != nil || string(b) != "through-vless" {
				t.Fatal(e, string(b))
			}
			conn, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", cp), time.Second)
			if e != nil {
				t.Fatal(e)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(2 * time.Second))
			conn.Write([]byte{5, 1, 0})
			pkt := make([]byte, 2)
			_, e = io.ReadFull(conn, pkt)
			if e != nil || pkt[1] != 255 {
				t.Fatal("no-auth accepted", pkt, e)
			}
		})
	}
}

func TestHybridHint(t *testing.T) {
	raw := strings.Replace(fixture(), "fp=chrome", "fp=firefox", 1) + "&authority=&spx=%2F&encryption=none&support-x25519mlkem768=true"
	p, e := parse(raw)
	if e != nil || p.FP != "firefox" || !offersHybrid(p.FP) {
		t.Fatal("Firefox hybrid profile rejected", e)
	}
	for _, s := range []string{strings.Replace(raw, "=true", "=false", 1), strings.Replace(raw, "fp=firefox", "fp=android", 1), raw + "&support-x25519mlkem768=true"} {
		if _, e := parse(s); e == nil {
			t.Fatal("unsupported hybrid configuration accepted")
		}
	}
}
