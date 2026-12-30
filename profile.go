package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	utls "github.com/refraction-networking/utls"
	xtls "github.com/xtls/xray-core/transport/internet/tls"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type profile struct {
	Host, ID, Transport, Security, FP string
	Port                              uint32
	Q                                 url.Values
}

var errBad = errors.New("Профиль VLESS не поддерживается: проверьте параметры транспорта, TLS/REALITY, UUID и адрес")
var errDummy = errors.New("Недоступный адрес или заглушка провайдера. Нужен стандартный VLESS-профиль для сторонних клиентов; приложение и HWID не имитируются")
var uuid = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var dnsLabel = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var denied = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16")}

func public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Zone() != "" {
		return false
	}
	if a.Is6() && !netip.MustParsePrefix("2000::/3").Contains(a) {
		return false
	}
	for _, p := range denied {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
func hostOK(s string) bool {
	if a, e := netip.ParseAddr(s); e == nil {
		return public(a)
	}
	s = strings.ToLower(s)
	if len(s) > 253 || !strings.Contains(s, ".") || strings.HasSuffix(s, ".localhost") || strings.HasSuffix(s, ".local") || strings.HasSuffix(s, ".internal") {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if !dnsLabel.MatchString(l) {
			return false
		}
	}
	return true
}
func parse(raw string) (profile, error) {
	var p profile
	if len(raw) > 4096 || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return p, errBad
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "vless" || u.User == nil || (u.Path != "" && u.Path != "/") {
		return p, errBad
	}
	if !hostOK(u.Hostname()) {
		return p, errDummy
	}
	if _, ok := u.User.Password(); ok || !uuid.MatchString(u.User.Username()) {
		return p, errBad
	}
	port, e := strconv.ParseUint(u.Port(), 10, 16)
	if e != nil || port == 0 {
		return p, errBad
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return p, errBad
	}
	allow := "|type|security|encryption|sni|fp|pbk|sid|spx|flow|serviceName|authority|mode|host|path|alpn|headerType|allowInsecure|support-x25519mlkem768|extra|"
	for k, v := range q {
		if !strings.Contains(allow, "|"+k+"|") || strings.Contains(k, "|") || len(v) != 1 || (k != "extra" && len(v[0]) > 512) || (k == "extra" && len(v[0]) > 3072) || strings.IndexFunc(v[0], unicode.IsControl) >= 0 {
			return p, errBad
		}
	}
	if e := q.Get("encryption"); e != "" && e != "none" {
		return p, errBad
	}
	if e := q.Get("allowInsecure"); e != "" && e != "0" && e != "false" {
		return p, errBad
	}
	p = profile{Host: u.Hostname(), ID: u.User.Username(), Port: uint32(port), Transport: q.Get("type"), Security: q.Get("security"), FP: q.Get("fp"), Q: q}
	switch p.Transport {
	case "", "raw", "tcp":
		p.Transport = "tcp"
	case "ws", "websocket":
		p.Transport = "websocket"
	case "xhttp", "splithttp":
		p.Transport = "splithttp"
	case "grpc":
	default:
		return p, errBad
	}
	if f := q.Get("flow"); f != "" && (f != "xtls-rprx-vision" || p.Transport != "tcp") {
		return p, errBad
	}
	if v := q.Get("headerType"); v != "" && v != "none" {
		return p, errBad
	}
	if p.Transport == "grpc" {
		switch q.Get("mode") {
		case "", "gun", "multi":
		default:
			return p, errBad
		}
	} else if p.Transport == "splithttp" {
		switch q.Get("mode") {
		case "", "auto", "packet-up", "stream-up", "stream-one":
		default:
			return p, errBad
		}
	} else if q.Get("mode") != "" {
		return p, errBad
	}
	switch p.FP {
	case "", "chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "randomized":
	default:
		return p, errBad
	}
	switch p.Security {
	case "reality":
		if p.FP == "" {
			p.FP = "chrome"
		}
		key, e := base64.RawURLEncoding.DecodeString(q.Get("pbk"))
		sid, e2 := hex.DecodeString(q.Get("sid"))
		if e != nil || len(key) != 32 || e2 != nil || len(sid) > 8 || !hostOK(q.Get("sni")) {
			return p, errBad
		}
		if sp := q.Get("spx"); sp != "" && (!strings.HasPrefix(sp, "/") || strings.ContainsAny(sp, "?#")) {
			return p, errBad
		}
	case "tls":
		if q.Get("sni") == "" {
			q.Set("sni", p.Host)
		}
		if !hostOK(q.Get("sni")) {
			return p, errBad
		}
	default:
		return p, errBad
	}
	if v, present := q["support-x25519mlkem768"]; present {
		// 3x-ui exports a capability hint for clients whose fingerprints need explicit opt-in.
		// Xray's current uTLS profiles offer hybrid key shares natively. Never downgrade
		// the fingerprint or claim support for one that cannot actually offer the group.
		if p.Security != "reality" || v[0] != "true" || !offersHybrid(p.FP) {
			return p, errors.New("Профиль требует настройки X25519MLKEM768, несовместимой с указанным fingerprint")
		}
	}
	if _, ok := q["extra"]; ok {
		if p.Transport != "splithttp" {
			return p, errExtra
		}
		if _, e := parseXHTTP(p); e != nil {
			return p, e
		}
	}
	return p, nil
}

func offersHybrid(fp string) bool {
	id := xtls.GetFingerprint(fp)
	if id == nil {
		return false
	}
	spec, e := utls.UTLSIdToSpec(*id)
	if e != nil {
		return false
	}
	curves, shares := false, false
	for _, ext := range spec.Extensions {
		switch v := ext.(type) {
		case *utls.SupportedCurvesExtension:
			for _, c := range v.Curves {
				if c == utls.X25519MLKEM768 {
					curves = true
				}
			}
		case *utls.KeyShareExtension:
			for _, k := range v.KeyShares {
				if k.Group == utls.X25519MLKEM768 {
					shares = true
				}
			}
		}
	}
	return curves && shares
}
func addresses(ctx context.Context, h string) ([]netip.Addr, error) {
	if !hostOK(h) {
		return nil, errDummy
	}
	if a, e := netip.ParseAddr(h); e == nil {
		return []netip.Addr{a}, nil
	}
	a, e := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
	if e != nil || len(a) == 0 {
		return nil, errors.New("DNS не вернул адрес узла")
	}
	var v4, v6 []netip.Addr
	for _, v := range a {
		v = v.Unmap()
		if !public(v) {
			return nil, errDummy
		}
		if v.Is4() {
			v4 = append(v4, v)
		} else {
			v6 = append(v6, v)
		}
	}
	return append(v4, v6...), nil
}
func fetch(ctx context.Context, raw string) (string, error) { return fetchWithID(ctx, raw, "") }
func fetchWithID(ctx context.Context, raw, id string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 2048 || u.Scheme != "https" || u.User != nil || !hostOK(u.Hostname()) || u.Fragment != "" {
		return "", errors.New("Нужна публичная HTTPS-ссылка подписки")
	}
	tr := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 32768, DialContext: func(ctx context.Context, n, hp string) (net.Conn, error) {
		h, p, e := net.SplitHostPort(hp)
		if e != nil {
			return nil, e
		}
		aa, e := addresses(ctx, h)
		if e != nil {
			return nil, e
		}
		for _, a := range aa {
			d := net.Dialer{Timeout: 3 * time.Second}
			c, e := d.DialContext(ctx, n, net.JoinHostPort(a.String(), p))
			if e == nil {
				return c, nil
			}
		}
		return nil, errors.New("Нет соединения")
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: 8 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return subscriptionRequest(ctx, client, raw, id)
}

var errHWIDNeeded = errors.New("Провайдер требует регистрацию устройства HWID")
var errHWIDLimit = errors.New("Достигнут лимит устройств подписки")
var errHWIDUnsupported = errors.New("Провайдер не принимает этот клиент или HWID")

func subscriptionRequest(ctx context.Context, client *http.Client, raw, id string) (string, error) {
	r, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return "", errBad
	}
	r.Header.Set("User-Agent", "XrayConnect/0.2.0-beta")
	if id != "" {
		r.Header.Set("x-hwid", id)
		r.Header.Set("x-device-os", "Linux")
	}
	resp, e := client.Do(r)
	if e != nil {
		return "", errors.New("Не удалось получить подписку по защищённому соединению")
	}
	defer resp.Body.Close()
	if strings.EqualFold(resp.Header.Get("x-hwid-max-devices-reached"), "true") || strings.EqualFold(resp.Header.Get("x-hwid-limit"), "true") {
		return "", errHWIDLimit
	}
	if strings.EqualFold(resp.Header.Get("x-hwid-not-supported"), "true") {
		if id == "" {
			return "", errHWIDNeeded
		}
		return "", errHWIDUnsupported
	}
	if resp.StatusCode != 200 {
		return "", errors.New("Провайдер не отдал стандартную подписку (отказ или перенаправление)")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 262145))
	if e != nil || len(b) > 262144 {
		return "", errBad
	}
	return string(b), nil
}
func entries(data string) ([]string, error) { rows, _, e := entriesStats(data); return rows, e }
func entriesStats(data string) ([]string, int, error) {
	if len(data) > 262144 {
		return nil, 0, errBad
	}
	data = strings.TrimSpace(data)
	if !strings.Contains(data, "://") {
		var dec []byte
		var e error
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			dec, e = enc.DecodeString(data)
			if e == nil {
				break
			}
		}
		if e != nil {
			return nil, 0, errBad
		}
		data = string(dec)
	}
	var good []string
	dummy := false
	rejected := 0
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "vless://") {
			rejected++
			continue
		}
		if _, e := parse(line); e == nil {
			if len(good) < maxStored {
				good = append(good, line)
			} else {
				rejected++
			}
		} else {
			rejected++
			if errors.Is(e, errDummy) {
				dummy = true
			}
		}
	}
	if len(good) == 0 {
		if dummy {
			return nil, rejected, errDummy
		}
		return nil, rejected, errBad
	}
	return good, rejected, nil
}
