package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"github.com/xtls/xray-core/app/proxyman"
	xn "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/freedom"
	"github.com/xtls/xray-core/proxy/vless"
	vi "github.com/xtls/xray-core/proxy/vless/inbound"
	xtls "github.com/xtls/xray-core/transport/internet/tls"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const syntheticExtra = `{"noGRPCHeader":false,"scMaxEachPostBytes":1000000,"scMinPostsIntervalMs":30,"xmux":{"cMaxReuseTimes":0,"hKeepAlivePeriod":0,"hMaxRequestTimes":"600-900","hMaxReusableSecs":"1800-3000","maxConcurrency":0,"maxConnections":3},"xPaddingBytes":"100-1000"}`

func xhttpURI(extra string) string {
	return "vless://c6f1540c-e385-45b0-878a-083d82ca09c6@proxy.example.org:443?security=tls&sni=front.example.org&fp=chrome&type=xhttp&mode=auto&host=front.example.org&path=%2Ffixture&alpn=h2&extra=" + url.QueryEscape(extra)
}
func TestXHTTPExtra(t *testing.T) {
	p, e := parse(xhttpURI(syntheticExtra))
	if e != nil {
		t.Fatal(e)
	}
	c, e := parseXHTTP(p)
	if e != nil || c.ScMaxEachPostBytes.To != 1000000 || c.ScMinPostsIntervalMs.To != 30 || c.Xmux.MaxConcurrency.To != 0 || c.Xmux.MaxConnections.To != 3 || c.Xmux.HMaxRequestTimes.From != 600 || c.XPaddingBytes.To != 1000 || c.NoGRPCHeader {
		t.Fatal("extra semantics")
	}
	for _, x := range []string{`{"unknown":true}`, `{"xPaddingBytes":"1-99999"}`, `{"xmux":{"maxConnections":1000}}`, `{"xmux":{"maxConcurrency":32,"maxConnections":4}}`, `{"noGRPCHeader":true,"noGRPCHeader":false}`, `{"downloadSettings":{"address":"example.org"}}`, `{"scMaxEachPostBytes":999999999}`, `{"xmux":{"hKeepAlivePeriod":999999}}`} {
		if _, e = parse(xhttpURI(x)); e == nil {
			t.Fatal("bad extra accepted")
		}
	}
	if _, e = parse(strings.Replace(xhttpURI(syntheticExtra), "type=xhttp", "type=tcp", 1)); e == nil {
		t.Fatal("extra on other protocol")
	}
}
func TestXHTTPTLSExtraRoundTrip(t *testing.T) {
	p, e := parse(xhttpURI(syntheticExtra))
	if e != nil {
		t.Fatal(e)
	}
	sp, cp := freePort(t), freePort(t)
	p.Host = "127.0.0.1"
	p.Port = sp
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tm := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "front.example.org"}, DNSNames: []string{"front.example.org"}, NotBefore: tm.Add(-time.Hour), NotAfter: tm.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kd, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		t.Fatal(e)
	}
	private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd})
	cc := build(p, "main-password", cp)
	srvConf := build(p, "unused", sp)
	sender, _ := cc.Outbound[0].SenderSettings.GetInstance()
	stream := sender.(*proxyman.SenderConfig).StreamSettings
	ct, _ := stream.SecuritySettings[0].GetInstance()
	clientTLS := ct.(*xtls.Config)
	clientTLS.Certificate = []*xtls.Certificate{{Certificate: cert, Usage: xtls.Certificate_AUTHORITY_VERIFY}}
	clientTLS.DisableSystemRoot = true
	stream.SecuritySettings[0] = serial.ToTypedMessage(clientTLS)
	cc.Outbound[0].SenderSettings = serial.ToTypedMessage(sender.(*proxyman.SenderConfig))
	serverSender, _ := srvConf.Outbound[0].SenderSettings.GetInstance()
	serverStream := serverSender.(*proxyman.SenderConfig).StreamSettings
	rs := serial.ToTypedMessage(&xtls.Config{Certificate: []*xtls.Certificate{{Certificate: cert, Key: private, Usage: xtls.Certificate_ENCIPHERMENT}}, NextProtocol: []string{"h2"}})
	serverStream.SecuritySettings = []*serial.TypedMessage{rs}
	serverStream.SecurityType = rs.Type
	srvConf.Inbound = []*core.InboundHandlerConfig{{ReceiverSettings: serial.ToTypedMessage(&proxyman.ReceiverConfig{Listen: xn.NewIPOrDomain(xn.ParseAddress("127.0.0.1")), PortList: &xn.PortList{Range: []*xn.PortRange{{From: sp, To: sp}}}, StreamSettings: serverStream}), ProxySettings: serial.ToTypedMessage(&vi.Config{Decryption: "none", Clients: []*protocol.User{{Account: serial.ToTypedMessage(&vless.Account{Id: p.ID})}}})}}
	srvConf.Outbound = []*core.OutboundHandlerConfig{{ProxySettings: serial.ToTypedMessage(&freedom.Config{})}}
	srv, e := core.New(srvConf)
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	if e = srv.Start(); e != nil {
		t.Fatal(e)
	}
	cl, e := core.New(cc)
	if e != nil {
		t.Fatal(e)
	}
	defer cl.Close()
	if e = cl.Start(); e != nil {
		t.Fatal(e)
	}
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "through-pool") }))
	defer echo.Close()
	if !getVia(context.Background(), int(cp), "main-password", echo.URL) {
		t.Fatal("XHTTP TLS extra end-to-end failed")
	}
}
