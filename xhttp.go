// SPDX-License-Identifier: MIT
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/xtls/xray-core/transport/internet/splithttp"
	"io"
	"strconv"
	"strings"
	"unicode"
)

var errExtra = errors.New("Неподдерживаемые параметры XHTTP extra")

// Object parser rejects duplicate and unknown keys, and all values are bounded.
func extraObject(b []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		return nil, errExtra
	}
	m := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil, errExtra
		}
		s, ok := k.(string)
		if !ok || len(s) > 60 || len(m) >= 32 {
			return nil, errExtra
		}
		if _, ok = m[s]; ok {
			return nil, errExtra
		}
		var r json.RawMessage
		if e = d.Decode(&r); e != nil {
			return nil, errExtra
		}
		m[s] = r
	}
	if _, e = d.Token(); e != nil {
		return nil, errExtra
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, errExtra
	}
	return m, nil
}
func extraRange(b []byte, max int32) (*splithttp.RangeConfig, error) {
	var s string
	if json.Unmarshal(b, &s) != nil {
		s = string(b)
	}
	part := strings.Split(s, "-")
	if len(part) > 2 || len(part) == 0 {
		return nil, errExtra
	}
	a, e := strconv.ParseInt(part[0], 10, 32)
	if e != nil || a < 0 || a > int64(max) {
		return nil, errExtra
	}
	z := a
	if len(part) == 2 {
		z, e = strconv.ParseInt(part[1], 10, 32)
		if e != nil || z < a || z > int64(max) {
			return nil, errExtra
		}
	}
	return &splithttp.RangeConfig{From: int32(a), To: int32(z)}, nil
}
func extraNum(b []byte, max int64) (int64, error) {
	var i int64
	if json.Unmarshal(b, &i) != nil || i < 0 || i > max {
		return 0, errExtra
	}
	return i, nil
}
func extraBool(b []byte) (bool, error) {
	if string(b) == "true" {
		return true, nil
	}
	if string(b) == "false" {
		return false, nil
	}
	return false, errExtra
}
func extraString(b []byte, max int) (string, error) {
	var s string
	if json.Unmarshal(b, &s) != nil || len(s) > max || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", errExtra
	}
	return s, nil
}
func parseXmux(b []byte) (*splithttp.XmuxConfig, error) {
	if string(b) == "null" {
		return nil, nil
	}
	m, e := extraObject(b)
	if e != nil {
		return nil, e
	}
	c := &splithttp.XmuxConfig{}
	for k, v := range m {
		switch k {
		case "maxConcurrency":
			c.MaxConcurrency, e = extraRange(v, 64)
		case "maxConnections":
			c.MaxConnections, e = extraRange(v, 16)
		case "cMaxReuseTimes":
			c.CMaxReuseTimes, e = extraRange(v, 100000)
		case "hMaxRequestTimes":
			c.HMaxRequestTimes, e = extraRange(v, 100000)
		case "hMaxReusableSecs":
			c.HMaxReusableSecs, e = extraRange(v, 86400)
		case "hKeepAlivePeriod":
			c.HKeepAlivePeriod, e = extraNum(v, 3600)
		default:
			return nil, errExtra
		}
		if e != nil {
			return nil, e
		}
	}
	if c.MaxConcurrency != nil && c.MaxConcurrency.To > 0 && c.MaxConnections != nil && c.MaxConnections.To > 0 {
		return nil, errExtra
	}
	return c, nil
}
func parseXHTTP(p profile) (*splithttp.Config, error) {
	c := &splithttp.Config{Host: p.Q.Get("host"), Path: p.Q.Get("path"), Mode: p.Q.Get("mode")}
	raw := p.Q.Get("extra")
	if raw == "" {
		return c, nil
	}
	if len(raw) > 3072 {
		return nil, errExtra
	}
	m, e := extraObject([]byte(raw))
	if e != nil {
		return nil, e
	}
	for k, v := range m {
		switch k {
		case "headers":
			if string(v) == "null" {
				continue
			}
			hm, err := extraObject(v)
			if err != nil || len(hm) > 12 {
				return nil, errExtra
			}
			c.Headers = map[string]string{}
			for h, b := range hm {
				if strings.EqualFold(h, "host") || strings.EqualFold(h, "connection") || strings.EqualFold(h, "content-length") || strings.EqualFold(h, "transfer-encoding") || strings.HasPrefix(h, ":") {
					return nil, errExtra
				}
				for _, r := range h {
					if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-') {
						return nil, errExtra
					}
				}
				s, err := extraString(b, 512)
				if err != nil {
					return nil, errExtra
				}
				c.Headers[h] = s
			}
		case "xPaddingBytes":
			c.XPaddingBytes, e = extraRange(v, 8192)
		case "noGRPCHeader":
			c.NoGRPCHeader, e = extraBool(v)
		case "noSSEHeader":
			c.NoSSEHeader, e = extraBool(v)
		case "scMaxEachPostBytes":
			c.ScMaxEachPostBytes, e = extraRange(v, 2*1024*1024)
		case "scMinPostsIntervalMs":
			c.ScMinPostsIntervalMs, e = extraRange(v, 10000)
		case "scMaxBufferedPosts":
			c.ScMaxBufferedPosts, e = extraNum(v, 32)
		case "scStreamUpServerSecs":
			c.ScStreamUpServerSecs, e = extraRange(v, 600)
		case "xmux":
			c.Xmux, e = parseXmux(v)
		case "downloadSettings":
			if string(v) != "null" && string(v) != "{}" {
				return nil, errExtra
			}
		case "xPaddingObfsMode":
			c.XPaddingObfsMode, e = extraBool(v)
		case "xPaddingKey":
			c.XPaddingKey, e = extraString(v, 64)
		case "xPaddingHeader":
			c.XPaddingHeader, e = extraString(v, 64)
		case "xPaddingPlacement":
			c.XPaddingPlacement, e = extraString(v, 32)
		case "xPaddingMethod":
			c.XPaddingMethod, e = extraString(v, 32)
		case "uplinkHTTPMethod":
			c.UplinkHTTPMethod, e = extraString(v, 16)
		case "sessionPlacement":
			c.SessionPlacement, e = extraString(v, 32)
		case "sessionKey":
			c.SessionKey, e = extraString(v, 64)
		case "seqPlacement":
			c.SeqPlacement, e = extraString(v, 32)
		case "seqKey":
			c.SeqKey, e = extraString(v, 64)
		case "uplinkDataPlacement":
			c.UplinkDataPlacement, e = extraString(v, 32)
		case "uplinkDataKey":
			c.UplinkDataKey, e = extraString(v, 64)
		case "uplinkChunkSize":
			c.UplinkChunkSize, e = extraRange(v, 2*1024*1024)
		case "serverMaxHeaderBytes":
			var n int64
			n, e = extraNum(v, 64*1024)
			c.ServerMaxHeaderBytes = int32(n)
		default:
			return nil, errExtra
		}
		if e != nil {
			return nil, e
		}
	}
	// Enumerated modes must match upstream's supported semantics; never silently ignore extras.
	for _, v := range []struct {
		s       string
		allowed string
	}{{c.XPaddingPlacement, "|queryInHeader|query|header|cookie|"}, {c.XPaddingMethod, "|repeat-x|tokenish|"}, {c.UplinkHTTPMethod, "|POST|PUT|GET|PATCH|"}, {c.SessionPlacement, "|path|query|header|cookie|"}, {c.SeqPlacement, "|path|query|header|cookie|"}, {c.UplinkDataPlacement, "|body|header|cookie|auto|"}} {
		if v.s != "" && !strings.Contains(v.allowed, "|"+v.s+"|") {
			return nil, errExtra
		}
	}
	return c, nil
}
