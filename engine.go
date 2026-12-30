package main

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"github.com/xtls/xray-core/app/dispatcher"
	xl "github.com/xtls/xray-core/app/log"
	"github.com/xtls/xray-core/app/policy"
	"github.com/xtls/xray-core/app/proxyman"
	_ "github.com/xtls/xray-core/app/proxyman/inbound"
	_ "github.com/xtls/xray-core/app/proxyman/outbound"
	xn "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/socks"
	"github.com/xtls/xray-core/proxy/vless"
	vo "github.com/xtls/xray-core/proxy/vless/outbound"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/grpc"
	"github.com/xtls/xray-core/transport/internet/reality"
	"github.com/xtls/xray-core/transport/internet/splithttp"
	"github.com/xtls/xray-core/transport/internet/tcp"
	"github.com/xtls/xray-core/transport/internet/tls"
	"github.com/xtls/xray-core/transport/internet/websocket"
	"strings"
)

const port = 25346

func build(p profile, password string, listenPort uint32) *core.Config {
	q := p.Q
	stream := &internet.StreamConfig{ProtocolName: p.Transport}
	var tr, sec *serial.TypedMessage
	switch p.Transport {
	case "tcp":
		tr = serial.ToTypedMessage(&tcp.Config{})
	case "grpc":
		tr = serial.ToTypedMessage(&grpc.Config{ServiceName: q.Get("serviceName"), Authority: q.Get("authority"), MultiMode: q.Get("mode") == "multi"})
	case "websocket":
		tr = serial.ToTypedMessage(&websocket.Config{Host: q.Get("host"), Path: q.Get("path")})
	case "splithttp":
		tr = serial.ToTypedMessage(&splithttp.Config{Host: q.Get("host"), Path: q.Get("path"), Mode: q.Get("mode")})
	}
	stream.TransportSettings = []*internet.TransportConfig{{ProtocolName: p.Transport, Settings: tr}}
	if p.Security == "reality" {
		pub, _ := base64.RawURLEncoding.DecodeString(q.Get("pbk"))
		sid := make([]byte, 8)
		hex.Decode(sid, []byte(q.Get("sid")))
		sp := q.Get("spx")
		if sp == "" {
			sp = "/"
		}
		sec = serial.ToTypedMessage(&reality.Config{Fingerprint: p.FP, ServerName: q.Get("sni"), PublicKey: pub, ShortId: sid, SpiderX: sp, SpiderY: make([]int64, 10)})
	} else {
		var alpn []string
		if q.Get("alpn") != "" {
			alpn = strings.Split(q.Get("alpn"), ",")
		}
		sec = serial.ToTypedMessage(&tls.Config{ServerName: q.Get("sni"), Fingerprint: q.Get("fp"), NextProtocol: alpn})
	}
	stream.SecurityType = sec.Type
	stream.SecuritySettings = []*serial.TypedMessage{sec}
	return &core.Config{App: []*serial.TypedMessage{serial.ToTypedMessage(&dispatcher.Config{}), serial.ToTypedMessage(&proxyman.InboundConfig{}), serial.ToTypedMessage(&proxyman.OutboundConfig{}), serial.ToTypedMessage(&xl.Config{}), serial.ToTypedMessage(&policy.Config{Level: map[uint32]*policy.Policy{0: {Buffer: &policy.Policy_Buffer{Connection: 32768}}}})}, Inbound: []*core.InboundHandlerConfig{{Tag: "local", ReceiverSettings: serial.ToTypedMessage(&proxyman.ReceiverConfig{Listen: xn.NewIPOrDomain(xn.ParseAddress("127.0.0.1")), PortList: &xn.PortList{Range: []*xn.PortRange{{From: listenPort, To: listenPort}}}}), ProxySettings: serial.ToTypedMessage(&socks.ServerConfig{AuthType: socks.AuthType_PASSWORD, Accounts: map[string]string{"jarvis": password}, UdpEnabled: false})}}, Outbound: []*core.OutboundHandlerConfig{{Tag: "only-vless", SenderSettings: serial.ToTypedMessage(&proxyman.SenderConfig{StreamSettings: stream}), ProxySettings: serial.ToTypedMessage(&vo.Config{Vnext: &protocol.ServerEndpoint{Address: xn.NewIPOrDomain(xn.ParseAddress(p.Host)), Port: p.Port, User: &protocol.User{Account: serial.ToTypedMessage(&vless.Account{Id: p.ID, Encryption: "none", Flow: q.Get("flow")})}}})}}}
}
func launch(p profile, password string) (*core.Instance, error) {
	svc, e := core.New(build(p, password, port))
	if e != nil {
		return nil, errors.New("Не удалось подготовить профиль Xray")
	}
	if e = svc.Start(); e != nil {
		svc.Close()
		return nil, errors.New("Не удалось запустить локальный SOCKS5 (возможно, порт занят)")
	}
	return svc, nil
}
