// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/routing"
	"google.golang.org/protobuf/types/known/durationpb"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxNodes = 8
const maxGroups = 4
const probePort = 25347
const stateLimit = 1024 * 1024
const maxStored = 128

var errLimit = errors.New("Достигнут предел: 4 источника, 128 узлов в каждом, 1024 байта на ссылку")

type group struct {
	ID       string   `json:"id"`
	Source   string   `json:"token,omitempty"`
	Nodes    []string `json:"vless"`
	Updated  int64    `json:"updated"`
	Issue    string   `json:"issue,omitempty"`
	HWID     bool     `json:"hwid,omitempty"`
	Rejected int      `json:"rejected,omitempty"`
}
type poolState struct {
	Password    string            `json:"password"`
	Enabled     bool              `json:"enabled"`
	Auto        bool              `json:"auto"`
	Active      string            `json:"active"`
	Preferred   string            `json:"preferred,omitempty"`
	Groups      []group           `json:"groups"`
	Ranking     []rankedNode      `json:"ranking,omitempty"`
	RankedAt    int64             `json:"ranked_at,omitempty"`
	BatchOffset int               `json:"batch_offset,omitempty"`
	Verified    []verifiedMetric  `json:"verified,omitempty"`
	Strict      bool              `json:"strict_confirmed,omitempty"`
	Trust       map[string]string `json:"service_trust,omitempty"`
}
type candidate struct {
	ID  string
	Raw string
	P   profile
}
type nodeHealth struct {
	good, bad int
	partial   int
	lastGood  int
	checked   time.Time
	retry     time.Time
}

func nodeID(raw string) string { h := sha256.Sum256([]byte(raw)); return hex.EncodeToString(h[:12]) }
func (s poolState) allNodes() ([]candidate, error) {
	if len(s.Groups) > maxGroups || len(s.Ranking) > maxGroups*maxStored || len(s.Verified) > maxNodes || len(s.Trust) > maxGroups*maxStored {
		return nil, errLimit
	}
	for id, v := range s.Trust {
		if len(id) != 24 || (v != "confirmed" && v != "rejected") {
			return nil, errBad
		}
		if _, e := hex.DecodeString(id); e != nil {
			return nil, errBad
		}
	}
	seen := map[string]bool{}
	gids := map[string]bool{}
	var out []candidate
	for _, g := range s.Groups {
		if g.ID == "" || gids[g.ID] || len(g.Nodes) > maxStored || len(g.Source) > 1024 {
			return nil, errLimit
		}
		gids[g.ID] = true
		for _, raw := range g.Nodes {
			if len(raw) > 4096 {
				return nil, errLimit
			}
			p, e := parse(raw)
			if e != nil {
				return nil, e
			}
			id := nodeID(raw)
			if !seen[id] {
				out = append(out, candidate{id, raw, p})
				seen[id] = true

			}
		}
	}
	return out, nil
}
func (s poolState) eligibleNodes() ([]candidate, error) {
	all, e := s.allNodes()
	if e != nil {
		return nil, e
	}
	if !s.Auto || !s.Strict {
		return all, nil
	}
	out := []candidate{}
	for _, n := range all {
		if s.Trust[n.ID] == "confirmed" {
			out = append(out, n)
		}
	}
	return out, nil
}
func (s *poolState) pruneTrust() {
	all, e := s.allNodes()
	if e != nil {
		return
	}
	known := map[string]bool{}
	for _, n := range all {
		known[n.ID] = true
	}
	for id := range s.Trust {
		if !known[id] {
			delete(s.Trust, id)
		}
	}
}
func (s *poolState) resetRanking() {
	s.Ranking = nil
	s.Verified = nil
	s.RankedAt = 0
	s.BatchOffset = 0
}
func (s poolState) nodes() ([]candidate, error) {
	all, e := s.eligibleNodes()
	if e != nil {
		return nil, e
	}
	if len(all) == 0 {
		return nil, nil
	}
	byID := map[string]candidate{}
	for _, n := range all {
		byID[n.ID] = n
	}
	out := []candidate{}
	seen := map[string]bool{}
	add := func(id string) {
		if n, ok := byID[id]; ok && !seen[id] && len(out) < maxNodes {
			out = append(out, n)
			seen[id] = true
		}
	}
	if s.Auto && s.rankingValid(time.Now()) {
		// First batch: fastest seven plus existing working fallback, if available.
		// When every loaded node fails, next batches are loaded sequentially (up to 8).
		offset := s.BatchOffset
		if offset < 0 || offset >= len(s.Ranking) {
			offset = 0
		}
		if offset == 0 && s.Active != "" {
			for _, r := range s.Ranking {
				if len(out) >= maxNodes-1 {
					break
				}
				if r.OK {
					add(r.ID)
				}
			}
			add(s.Active)
		}
		for _, r := range s.Ranking[offset:] {
			add(r.ID)
		}
		if offset > 0 && len(out) < maxNodes {
			for _, r := range s.Ranking[:offset] {
				add(r.ID)
			}
		}

	} else {
		add(s.Preferred)
	}
	if len(s.Groups) > 0 && len(s.Groups[0].Nodes) > 0 {
		add(nodeID(s.Groups[0].Nodes[0]))
	}
	for i := 0; i < maxStored; i++ {
		for _, g := range s.Groups {
			if i < len(g.Nodes) {
				add(nodeID(g.Nodes[i]))
			}
		}
	}
	return out, nil
}
func sameNodes(a, b []candidate) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}
func writePool(path string, s poolState) error {
	b, e := json.Marshal(s)
	if e != nil || len(b) > stateLimit {
		return errLimit
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".xc-pool-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(f.Name(), path)
	}
	return e
}
func readPool(path string) (poolState, error) {
	var s poolState
	f, e := os.Open(path)
	if e != nil {
		return s, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, stateLimit+1))
	if e != nil || len(b) > stateLimit || json.Unmarshal(b, &s) != nil || (len(s.Password) != 32 && !(len(s.Groups) == 0 && !s.Enabled && s.Password == "")) {
		return s, errBad
	}
	if !s.Strict {
		s.Strict = true
		s.resetRanking()
	} // Never migrate keyless verification into trust.
	if _, e = s.nodes(); e != nil {
		return s, e
	}
	return s, nil
}

// Router always returns a concrete route. Unselected/unknown tags target a deliberately
// absent outbound: Xray dispatcher closes them, and never invokes its default outbound.
// A stable public SOCKS inbound serves only the chosen slot; dedicated loopback sockets
// are for checks and use separate random auth not exposed in UI.
type poolRouter struct {
	selected atomic.Int32
	lastUse  atomic.Int64
	routing.DefaultRouter
}
type route struct {
	routing.Context
	tag string
}

func (r route) GetOutboundGroupTags() []string { return nil }
func (r route) GetOutboundTag() string         { return r.tag }
func (r route) GetRuleTag() string             { return "pool" }
func (r *poolRouter) PickRoute(c routing.Context) (routing.Route, error) {
	tag := "reject-unconfigured"
	if c.GetInboundTag() == "pool-main" {
		r.lastUse.Store(time.Now().Unix())
		i := r.selected.Load()
		if i > 0 && i <= maxNodes {
			tag = fmt.Sprintf("pool-%d", i)
		}
	} else if strings.HasPrefix(c.GetInboundTag(), "pool-probe-") {
		i, e := strconv.Atoi(strings.TrimPrefix(c.GetInboundTag(), "pool-probe-"))
		if e == nil && i > 0 && i <= maxNodes {
			tag = fmt.Sprintf("pool-%d", i)
		}
	}
	return route{c, tag}, nil
}
func init() {
	common.Must(common.RegisterConfig((*durationpb.Duration)(nil), func(context.Context, interface{}) (interface{}, error) { return &poolRouter{}, nil }))
}
func randomPass() (string, error) {
	b := make([]byte, 24)
	_, e := rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b), e
}
func makePoolConfig(nodes []candidate, mainPass, probePass string) *core.Config {
	if len(nodes) == 0 {
		return nil
	}
	cfg := build(nodes[0].P, mainPass, port)
	cfg.Inbound[0].Tag = "pool-main"
	cfg.Outbound = nil
	cfg.App = append([]*serial.TypedMessage{serial.ToTypedMessage(&durationpb.Duration{})}, cfg.App...)
	for i, n := range nodes {
		if n.P.Host == "" {
			continue
		}
		c := build(n.P, probePass, uint32(probePort+i))
		c.Inbound[0].Tag = fmt.Sprintf("pool-probe-%d", i+1)
		c.Outbound[0].Tag = fmt.Sprintf("pool-%d", i+1)
		cfg.Inbound = append(cfg.Inbound, c.Inbound[0])
		cfg.Outbound = append(cfg.Outbound, c.Outbound[0])
	}
	return cfg
}
func readyIPv4() bool {
	b, e := os.ReadFile("/proc/net/route")
	if e != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		v := strings.Fields(l)
		if len(v) < 4 || v[1] != "00000000" {
			continue
		}
		flags, e := strconv.ParseUint(v[3], 16, 16)
		if e != nil || flags&1 == 0 {
			continue
		}
		iface, e := net.InterfaceByName(v[0])
		if e != nil || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, e := iface.Addrs()
		if e != nil {
			continue
		}
		for _, a := range addrs {
			ip, _, _ := net.ParseCIDR(a.String())
			if ip != nil && ip.To4() != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() {
				return true
			}
		}
	}
	return false
}

// Two independent targets; GET is constrained to fixed HTTPS endpoints through a SOCKS
// dialer without direct fallback. Redirects and credentials in URLs are forbidden.
func checkNode(ctx context.Context, index int, password string) (good int) {
	return measureFast(ctx, index, password).good
}

// Single serialized controller protects pool state. Network and health checks are bounded
// background jobs. The active route swaps atomically; established traffic is not rerouted.
type poolApp struct {
	lastRescuedID   string
	linkDown        bool
	lastLinkRebuild time.Time
	nextRescue      time.Time
	rescueCursor    int
	nextBatchAt     time.Time
	wrapPending     bool
	fastProbe       func(context.Context, int, string) latency
	fastMetrics     map[string]latency
	probeReports    map[string]latency
	trustPending    string
	trustGeneration uint64
	trustExpiry     time.Time
	rankCancel      context.CancelFunc
	lastStandby     time.Time
	standbyCursor   int
	lastFast        time.Time
	manualPreferred string
	diag            diagnosticState
	tcpMeasure      func(context.Context, profile) tcpResult
	serviceMeasure  func(context.Context, int, string) []serviceResult

	mu             sync.Mutex
	path           string
	s              poolState
	nodes          []candidate
	health         []nodeHealth
	svc            *core.Instance
	router         *poolRouter
	probePass      string
	active         int
	lastSwitch     time.Time
	lastReResolve  time.Time
	generation     uint64
	status         string
	done           chan struct{}
	wake           chan struct{}
	busy           bool
	nextCursor     int
	check          func(context.Context, int, string) int
	online         func() bool
	starter        func([]candidate, string, string) (*core.Instance, *poolRouter, error)
	clock          func() time.Time
	pendingRefresh bool
	nextRefresh    time.Time
}

func newPool(path string) *poolApp {
	a := &poolApp{path: path, active: -1, done: make(chan struct{}), wake: make(chan struct{}, 1), status: "Не настроен", s: poolState{Strict: true}, nextRefresh: time.Now().Add(6 * time.Hour), online: readyIPv4, clock: time.Now, starter: startPool}
	s, e := readPool(path)
	if e == nil {
		a.s = s
		a.status = "Остановлен"
		if s.Auto {
			if n, _ := s.eligibleNodes(); len(n) == 0 {
				a.status = "Авто: нет подтверждённых оператором узлов; выход закрыт"
			}
		}
	} else if os.IsNotExist(e) {
		old := newApp(filepath.Join(filepath.Dir(path), "profile.json")).s
		if old.URI != "" {
			a.s = poolState{Password: old.Password, Enabled: old.Enabled, Auto: false, Strict: true, Preferred: nodeID(old.URI), Groups: []group{{ID: "g1", Nodes: []string{old.URI}}}, Active: nodeID(old.URI)}
			a.status = "Перенесён профиль 0.1.2; оригинал сохранён для отката"
		}
	} else {
		a.status = "Файл пула повреждён; не перезаписывается до явного удаления"
	}
	return a
}
func startPool(nodes []candidate, pass, probe string) (*core.Instance, *poolRouter, error) {
	if len(nodes) == 0 {
		return nil, nil, errBad
	}
	if n := available(); n >= 0 && n < 42*1024 {
		return nil, nil, errors.New("Недостаточно RAM для запуска ядра")
	}
	resolved := make([]candidate, len(nodes))
	copy(resolved, nodes)
	for i, n := range resolved {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		ips, e := addresses(ctx, n.P.Host)
		cancel()
		if e != nil {
			resolved[i].P.Host = ""
			continue
		}
		if n.P.Transport == "websocket" || n.P.Transport == "splithttp" {
			if n.P.Q.Get("host") == "" {
				n.P.Q.Set("host", n.P.Host)
			}
		}
		n.P.Host = ips[0].String()
		resolved[i] = n
	}
	okCount := 0
	for _, n := range resolved {
		if n.P.Host != "" {
			okCount++
		}
	}
	if okCount == 0 {
		return nil, nil, errors.New("DNS всех узлов недоступен")
	}
	cfg := makePoolConfig(resolved, pass, probe)
	s, e := core.New(cfg)
	if e != nil {
		return nil, nil, errors.New("Не удалось подготовить пул")
	}
	r, ok := s.GetFeature(routing.RouterType()).(*poolRouter)
	if !ok {
		s.Close()
		return nil, nil, errors.New("Не установлен безопасный маршрутизатор")
	}
	if e = s.Start(); e != nil {
		s.Close()
		return nil, nil, errors.New("Порты заняты или ядро не запустилось")
	}
	return s, r, nil
}
func (a *poolApp) halt() {
	a.linkDown = false
	a.lastRescuedID = ""
	a.cancelDiagnostic()
	a.cancelRanking()
	a.manualPreferred = ""
	if a.router != nil {
		a.router.selected.Store(0)
	}
	if a.svc != nil {
		a.svc.Close()
	}
	a.svc = nil
	a.router = nil
	a.active = -1
	a.nodes = nil
	a.health = nil
	a.generation++
	a.status = "Остановлен"
}
func (a *poolApp) apply(s poolState) error {
	s.pruneTrust()
	nodes, e := s.nodes()
	if e != nil {
		return e
	}
	if s.Password == "" {
		s.Password, e = randomPass()
		if e != nil {
			return errors.New("Не удалось создать пароль")
		}
	}
	if sameNodes(nodes, a.nodes) && s.Enabled == a.s.Enabled && a.router != nil {
		if e := writePool(a.path, s); e != nil {
			return errors.New("Не удалось сохранить")
		}
		oldPref := a.s.Preferred
		a.s = s
		if oldPref != s.Preferred && len(a.nodes) > 0 && a.nodes[0].ID == s.Preferred {
			if a.health[0].good >= 2 && a.clock().Sub(a.health[0].checked) <= 75*time.Second {
				a.choose(0)
			} else {
				a.lastSwitch = time.Time{}
			}
		}
		a.status = "Настройки источников сохранены; рабочий маршрут не прерывался"
		a.generation++
		return nil
	}
	old := a.s
	was := a.svc != nil || a.router != nil
	probe, e := randomPass()
	if e != nil {
		return errors.New("Не удалось создать пароль проверки")
	}
	a.halt()
	if s.Enabled && len(nodes) > 0 {
		a.svc, a.router, e = a.starter(nodes, s.Password, probe)
		if e != nil {
			a.rollback(old, was)
			return e
		}
	}
	if e = writePool(a.path, s); e != nil {
		a.halt()
		a.rollback(old, was)
		return errors.New("Сохранение не удалось; старая конфигурация восстановлена")
	}
	a.s = s
	a.nodes = nodes
	a.probePass = probe
	a.health = make([]nodeHealth, len(nodes))
	a.fastMetrics = map[string]latency{}
	if s.Auto {
		for _, v := range s.Verified {
			at := time.Unix(v.At, 0)
			if v.MS >= 0 && v.MS <= 2000 && a.clock().Sub(at) >= 0 && a.clock().Sub(at) < fastFresh {
				a.fastMetrics[v.ID] = latency{good: 2, ms: v.MS, at: at}
			}
		}
	}
	a.lastStandby = time.Time{}
	a.active = -1
	a.lastSwitch = time.Time{}
	a.nextCursor = 0
	if s.Enabled && len(nodes) > 0 {
		a.status = "Проверка узлов; выход закрыт до подтверждения"
	} else if s.Enabled {
		a.status = "Не получены рабочие конфигурации; выход закрыт"
		if s.Auto && s.Strict {
			a.status = "Авто: нет подтверждённых оператором узлов; выход закрыт"
		}
	} else {
		a.status = "Остановлен"
	}
	a.signal()
	return nil
}
func (a *poolApp) rollback(s poolState, was bool) {
	a.s = s
	if !was || !s.Enabled {
		return
	}
	nodes, e := s.nodes()
	if e != nil {
		return
	}
	probe, e := randomPass()
	if e != nil {
		return
	}
	a.svc, a.router, e = a.starter(nodes, s.Password, probe)
	if e != nil {
		a.status = "Старый профиль сохранён, повторите запуск"
		return
	}
	a.nodes = nodes
	a.health = make([]nodeHealth, len(nodes))
	a.probePass = probe
	a.status = "Восстановлен предыдущий пул; проверка"
	a.signal()
}
func (a *poolApp) signal() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}
func (a *poolApp) choose(i int) {
	if i >= 0 && a.s.Auto && a.s.Strict && a.s.Trust[a.nodes[i].ID] != "confirmed" {
		i = -1
	}
	a.active = i
	a.lastFast = time.Time{}
	if a.router != nil {
		a.router.selected.Store(int32(i + 1))
	}
	if i >= 0 {
		a.lastSwitch = a.clock()
		a.s.Active = a.nodes[i].ID
		if a.s.Auto {
			a.s.Verified = nil
			for _, n := range a.nodes {
				v := a.fastMetrics[n.ID]
				if v.good == 2 && a.clock().Sub(v.at) < fastFresh {
					a.s.Verified = append(a.s.Verified, verifiedMetric{n.ID, v.ms, v.at.Unix()})
				}
			}
		}
		_ = writePool(a.path, a.s)
		a.status = fmt.Sprintf("Проверен узел %d/%d (%s)", i+1, len(a.nodes), a.nodes[i].P.Transport)
	} else {
		a.status = "Нет подтверждённого доступного узла; выход закрыт"
	}
}
func (a *poolApp) observe(i, good int, now time.Time) {
	h := &a.health[i]
	h.checked = now
	h.lastGood = good
	if good == 2 {
		h.good++
		h.bad = 0
	} else if good == 0 {
		h.bad++
		h.good = 0
		if h.bad >= 3 {
			h.retry = now.Add(90 * time.Second)
		}
	} else {
		h.bad = 0
		h.good = 0
	}
	if i == a.active && h.bad >= 3 {
		a.choose(-1)
	}
	// A user-selected target is an explicit new preference. It still needs two
	// successful cycles, but must not be delayed by an automatic failback hold-down.
	if a.manualPreferred != "" && a.nodes[i].ID == a.manualPreferred && h.good >= 2 && now.Sub(h.checked) <= 75*time.Second {
		a.choose(i)
		a.manualPreferred = ""
		return
	}
	order := a.orderedSlots()
	if a.active < 0 {
		for orderIndex, j := range order {
			if !a.s.Auto && orderIndex != 0 {
				continue
			}
			k := a.health[j]
			if k.good >= 2 && now.Sub(k.checked) <= 75*time.Second {
				a.choose(j)
				return
			}
		}
	} else if a.s.Auto && now.Sub(a.lastSwitch) >= 5*time.Minute {
		for _, j := range order {
			if j == a.active {
				break
			}
			k := a.health[j]
			if k.good >= 3 && now.Sub(k.checked) <= 75*time.Second {
				a.choose(j)
				break
			}
		}
	}

}
func (a *poolApp) cycle() {
	a.mu.Lock()
	if !a.s.Enabled || a.router == nil || a.busy || len(a.nodes) == 0 {
		a.mu.Unlock()
		return
	}
	if !a.online() {
		a.status = "Нет локальной IPv4-сети; переключение приостановлено"
		for i := range a.health {
			a.health[i] = nodeHealth{}
		}
		a.mu.Unlock()
		return
	}
	gen := a.generation
	pass := a.probePass
	now := a.clock()
	idx := a.nextCursor % len(a.nodes)
	a.nextCursor++
	if a.active < 0 {
		for j, k := range a.health {
			if k.good == 1 && now.Sub(k.checked) <= 75*time.Second {
				idx = j
				break
			}
		}
	}
	if a.active >= 0 && a.nextCursor%2 == 1 {
		idx = a.active
	} else if a.active >= 0 {
		idx = (a.nextCursor / 2) % len(a.nodes)
		if idx == a.active && len(a.nodes) > 1 {
			idx = (idx + 1) % len(a.nodes)
		}
	}
	if !a.s.Auto {
		if a.active >= 0 {
			idx = a.active
		} else {
			order := a.orderedSlots()
			if len(order) > 0 {
				idx = order[0]
			} else {
				idx = 0
			}
		}
	}
	if a.manualPreferred != "" {
		for j, n := range a.nodes {
			if n.ID == a.manualPreferred && (a.active < 0 || a.nextCursor%2 == 0) && !a.health[j].retry.After(now) {
				idx = j
				break
			}
		}
	}
	if a.health[idx].retry.After(now) && idx != a.active {
		a.mu.Unlock()
		return
	}
	a.busy = true
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 11*time.Second)
	var result latency
	var good int
	if a.check != nil {
		good = a.check(ctx, idx, pass)
	} else {
		result = measureFast(ctx, idx, pass)
		good = result.good
	}
	cancel()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.busy = false
	if gen != a.generation || a.router == nil || !a.online() {
		return
	}
	if a.check == nil {
		result.at = a.clock()
		a.recordProbeReport(a.nodes[idx].ID, result)
	}
	a.observe(idx, good, a.clock())
}

// All functions except watchLink are called with mu held. A down edge
// invalidates in-flight observations and closes only the main data route. The
// loopback listener stays available, but cannot select a direct outbound.
func (a *poolApp) markLinkDown() {
	if !a.s.Auto || !a.s.Enabled {
		return
	}
	if !a.linkDown {
		a.linkDown = true
		a.choose(-1)
		a.cancelRanking()
		a.cancelDiagnostic()
		a.generation++
		a.fastMetrics = nil
		a.probeReports = nil
		a.s.resetRanking()
		a.diag.tcp = nil
		a.diag.services = nil
		a.diag.serviceNode = ""
		for i := range a.health {
			a.health[i] = nodeHealth{}
		}
		a.lastFast = time.Time{}
		a.lastStandby = time.Time{}
		a.nextRescue = time.Time{}
		a.nextBatchAt = time.Time{}
		a.wrapPending = false
		a.rescueCursor = 0
	}
	a.status = "Нет локальной IPv4-сети; выход закрыт до новой проверки"
}
func (a *poolApp) recoverLink() bool {
	if !a.linkDown {
		return true
	}
	// Fresh local address after network loss: recreate only our own Xray
	// instance to resolve its peers again. Limit rebuilds on flapping links.
	now := a.clock()
	if !a.lastLinkRebuild.IsZero() && now.Sub(a.lastLinkRebuild) < 10*time.Second {
		a.status = "IPv4 восстановлен; ждём устойчивого соединения перед проверкой"
		return false
	}
	a.linkDown = false
	a.lastLinkRebuild = now
	a.lastReResolve = now
	s := clonePool(a.s)
	a.halt()
	if err := a.apply(s); err != nil {
		a.status = err.Error()
		a.linkDown = true
		return false
	}
	return a.router != nil
}

// Observe local link independently of HTTPS work, which can span several
// ticks. This performs only a local route/interface query, not an Internet ping.
func (a *poolApp) watchLink() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-a.done:
			return
		case <-t.C:
		}
		a.mu.Lock()
		if a.s.Auto && a.s.Enabled && !stopped(a.done) {
			if !a.online() {
				a.markLinkDown()
			} else if a.linkDown {
				a.signal()
			}
		}
		a.mu.Unlock()
	}
}
func (a *poolApp) loop() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	low := 0
	for {
		select {
		case <-a.done:
			return
		case <-a.wake:
		case <-t.C:
		}
		a.mu.Lock()
		if stopped(a.done) {
			a.mu.Unlock()
			return
		}
		nodes, _ := a.s.nodes()
		if a.linkDown && a.s.Auto && a.s.Enabled && a.online() && !a.pendingRefresh {
			a.recoverLink()
		}
		if !a.linkDown && a.router == nil && a.s.Enabled && a.s.Password != "" && len(nodes) > 0 && a.online() && !a.pendingRefresh {
			if e := a.apply(a.s); e != nil {
				a.status = e.Error()
			}
		}
		if a.router != nil && available() >= 0 && available() < 16*1024 {
			low++
		} else {
			low = 0
		}
		if low >= 2 {
			a.halt()
			a.s.Enabled = false
			_ = writePool(a.path, a.s)
			a.status = "Остановлен: мало памяти"
		}
		due := a.s.Enabled && a.clock().After(a.nextRefresh)
		if due {
			a.nextRefresh = a.clock().Add(6 * time.Hour)
		}
		a.mu.Unlock()
		a.mu.Lock()
		auto := a.s.Auto
		a.mu.Unlock()
		if auto {
			a.fastCycle()
		} else {
			a.cycle()
		}
		a.mu.Lock()
		if a.active < 0 && a.router != nil && a.online() && !a.pendingRefresh && a.clock().Sub(a.lastReResolve) >= 3*time.Minute {
			allBad := len(a.health) > 0
			for _, h := range a.health {
				if (a.s.Auto && h.bad < 1) || (!a.s.Auto && h.bad < 3) {
					allBad = false
				}
			}
			if allBad {
				a.lastReResolve = a.clock()
				s := clonePool(a.s)
				a.halt()
				if e := a.apply(s); e != nil {
					a.status = e.Error()
				}
			}
		}
		if !a.linkDown && a.s.Auto && a.s.Enabled && len(nodes) > 0 && a.online() && !a.pendingRefresh && !a.diag.running && a.rankCancel == nil && !a.s.rankingValid(a.clock()) {
			gen := a.generation
			state := clonePool(a.s)
			a.pendingRefresh = true
			go func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				defer func() { a.pendingRefresh = false }()
				if gen != a.generation || stopped(a.done) {
					return
				}
				state, e := a.prepareRank(state)
				if e != nil || gen != a.generation {
					return
				}
				state.Active = a.s.Active
				if e = writePool(a.path, state); e == nil {
					a.s = state
					a.status = "TCP-рейтинг обновлён; текущий проверенный маршрут сохранён"
				}
			}()
		}
		a.mu.Unlock()
		if due {
			a.refresh(false)
		}
	}
}
func clonePool(s poolState) poolState {
	b, _ := json.Marshal(s)
	var c poolState
	_ = json.Unmarshal(b, &c)
	return c
}
func deviceID(path string) (string, error) {
	f, e := os.Open(path)
	if e == nil {
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 1025))
		var v struct {
			Token string `json:"token"`
		}
		if e == nil && len(b) <= 1024 && json.Unmarshal(b, &v) == nil && len(v.Token) == 32 {
			if _, e = hex.DecodeString(v.Token); e == nil {
				return v.Token, nil
			}
		}
		return "", errors.New("Локальный HWID повреждён; не регистрирую новое устройство автоматически")
	}
	if !os.IsNotExist(e) {
		return "", errors.New("Не удалось прочитать HWID")
	}
	b := make([]byte, 16)
	if _, e = rand.Read(b); e != nil {
		return "", errors.New("Не удалось создать HWID")
	}
	id := hex.EncodeToString(b)
	data, _ := json.Marshal(obj{"token": id})
	tmp, e := os.CreateTemp(filepath.Dir(path), ".xc-id-")
	if e != nil {
		return "", errors.New("Не удалось сохранить HWID")
	}
	defer os.Remove(tmp.Name())
	if _, e = tmp.Write(data); e == nil {
		e = tmp.Sync()
	}
	ce := tmp.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Link(tmp.Name(), path)
	}
	if e != nil {
		return "", errors.New("Не удалось сохранить HWID; регистрация отменена")
	}
	return id, nil
}
func readSource(raw string) (group, error) { return readSourceID(raw, "") }
func readSourceID(raw, id string) (group, error) {
	if len(raw) > 1024 {
		return group{}, errLimit
	}
	raw = strings.TrimSpace(raw)
	g := group{ID: nodeID(raw), Updated: time.Now().Unix(), HWID: id != ""}
	data := raw
	if strings.HasPrefix(raw, "https://") {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var e error
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Scheme != "https" || !hostOK(u.Hostname()) || u.Fragment != "" {
			return group{}, errBad
		}
		g.Source = raw
		data, e = fetchWithID(ctx, raw, id)
		if e != nil {
			g.Issue = e.Error()
			return g, nil
		}
	}
	rows, rejected, e := entriesStats(data)
	g.Rejected = rejected
	if e != nil {
		if g.Source != "" {
			g.Issue = "Не получены рабочие конфигурации"
			return g, nil
		}
		return group{}, e
	}
	for _, r := range rows {
		if len(r) <= 4096 {
			g.Nodes = append(g.Nodes, r)
		}
	}
	if len(g.Nodes) == 0 || len(g.Nodes) > maxStored {
		if g.Source != "" {
			g.Issue = "Не получены рабочие конфигурации"
			g.Nodes = nil
			return g, nil
		}
		return group{}, errLimit
	}
	if rejected > 0 {
		g.Issue = fmt.Sprintf("Пропущено несовместимых: %d", rejected)
	}
	return g, nil
}
func (a *poolApp) refresh(manual bool) {
	a.mu.Lock()
	if a.pendingRefresh || (!manual && !a.online()) {
		a.mu.Unlock()
		return
	}
	a.pendingRefresh = true
	old := clonePool(a.s)
	gen := a.generation
	a.mu.Unlock()
	next := clonePool(old)
	changed := false
	for i, g := range next.Groups {
		if g.Source == "" {
			continue
		}
		id := ""
		if g.HWID {
			var e error
			id, e = deviceID(filepath.Join(filepath.Dir(a.path), "device-identity.json"))
			if e != nil {
				continue
			}
		}
		n, e := readSourceID(g.Source, id)
		if e == nil {
			n.ID = g.ID
			if len(n.Nodes) == 0 && len(g.Nodes) > 0 {
				n.Nodes = g.Nodes
				n.Issue = "Обновление не удалось; сохранены прежние узлы"
			}
			if strings.Join(n.Nodes, "\n") != strings.Join(g.Nodes, "\n") || n.Issue != g.Issue || n.Rejected != g.Rejected {
				next.Groups[i] = n
				changed = true
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pendingRefresh = false
	if gen != a.generation || stopped(a.done) {
		return
	}
	if changed {
		if _, e := next.nodes(); e != nil {
			a.status = "Обновление отклонено: превышен предел пула"
			return
		}
		if next.Auto {
			a.pendingRefresh = true
			var e error
			next, e = a.prepareRank(next)
			a.pendingRefresh = false
			if e != nil {
				return
			}
		}
		if e := a.apply(next); e != nil {
			a.status = "Обновление не применено; сохранён прежний пул"
		}
	} else if manual {
		a.status = "Обновление завершено; новых пригодных узлов нет"
	}
}
func (a *poolApp) queue(fn func()) obj {
	if a.pendingRefresh {
		return msg("Уже выполняется операция")
	}
	go fn()
	return msg("Операция запущена; результат в Статусе")
}
func (a *poolApp) panel(action, step, value string) obj {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch action {
	case "hwid", "import":
		if action == "hwid" && step == "" {
			return obj{"prompt": obj{"step": "consent", "type": "select", "label": "Зарегистрировать эту колонку как новое устройство? Может занять слот подписки.", "options": []obj{{"label": "Разрешаю регистрацию", "value": "yes"}, {"label": "Отмена", "value": "no"}}}}
		}
		if action == "hwid" && step == "consent" {
			if value != "yes" {
				return msg("Отменено")
			}
			return prompt("source-hwid", "password", "Вставьте HTTPS-подписку для регистрации этой колонки")
		}
		if step == "" {
			return prompt("source", "password", "Добавить VLESS или обычную HTTPS-подписку (до 128 узлов)")
		}
		if (action == "import" && step != "source") || (action == "hwid" && step != "source-hwid") {
			return msg("Некорректный шаг")
		}
		if len(value) > 1024 {
			return msg(errLimit.Error())
		}
		if a.pendingRefresh {
			return msg("Дождитесь текущей операции")
		}
		gen := a.generation
		a.pendingRefresh = true
		go func() {
			id := ""
			var e error
			if action == "hwid" {
				if !strings.HasPrefix(strings.TrimSpace(value), "https://") {
					e = errBad
				} else {
					id, e = deviceID(filepath.Join(filepath.Dir(a.path), "device-identity.json"))
				}
			}
			var g group
			if e == nil {
				g, e = readSourceID(value, id)
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			a.pendingRefresh = false
			if gen != a.generation || stopped(a.done) {
				return
			}
			if e != nil {
				a.status = e.Error()
				return
			}
			s := clonePool(a.s)
			if len(s.Groups) == 0 {
				s.Auto = false
				s.Strict = true
				s.Enabled = true
			}
			found := false
			for i, old := range s.Groups {
				if old.ID == g.ID {
					if len(g.Nodes) == 0 && len(old.Nodes) > 0 {
						g.Nodes = old.Nodes
						g.Issue = "Обновление не удалось; сохранены прежние узлы"
					}
					s.Groups[i] = g
					found = true
					break
				}
			}
			if !found {
				s.Groups = append(s.Groups, g)
			}
			a.pendingRefresh = true
			if s.Auto {
				s, e = a.prepareRank(s)
			}
			a.pendingRefresh = false
			if e != nil {
				return
			}
			if gen != a.generation || stopped(a.done) {
				return
			}
			if e = a.apply(s); e != nil {
				a.status = e.Error()
			}
		}()
		return msg("Импорт запущен. Прежняя конфигурация сохраняется при ошибке; результат в Статусе.")
	case "list", "prefer":
		if step == "" {
			opts := []obj{}
			for i, g := range a.s.Groups {
				kind := "ручной VLESS"
				if g.Source != "" {
					kind = "подписка"
				}
				label := fmt.Sprintf("%d. %s · %d узлов", i+1, kind, len(g.Nodes))
				if g.Issue != "" {
					label += " · " + g.Issue
				}
				opts = append(opts, obj{"label": boundedText(label, 120), "value": g.ID})
			}
			if len(opts) == 0 {
				return msg("Нет источников")
			}
			return obj{"prompt": obj{"step": "group", "type": "select", "label": "Источники", "options": opts}}
		}
		if step == "group" {
			for _, g := range a.s.Groups {
				if g.ID != value {
					continue
				}
				if len(g.Nodes) == 0 {
					return msg("Не получены рабочие конфигурации. Проверьте официальный экспорт и обновите подписку.")
				}
				return a.groupPage(g, 0)
			}
			return msg("Источник удалён")
		}
		if step == "node" {
			if out, ok := a.navigatePage(value); ok {
				return out
			}
			s := clonePool(a.s)
			all, e := s.allNodes()
			if e != nil {
				return msg(e.Error())
			}
			for _, n := range all {
				if n.ID == value {
					if action == "list" {
						return msg(a.nodeLabel(0, n.Raw) + "\n" + a.probeReport(n.ID))
					}
					if a.pendingRefresh {
						return msg("Дождитесь текущей операции")
					}
					s.Preferred = value
					s.Auto = false
					// If already in the current engine, save preference without restarting the live route.
					for j, existing := range a.nodes {
						if existing.ID != value || a.router == nil {
							continue
						}
						if e := writePool(a.path, s); e != nil {
							return msg("Не удалось сохранить приоритет")
						}
						a.s = s
						a.manualPreferred = value
						h := a.health[j]
						if h.good >= 2 && a.clock().Sub(h.checked) <= 75*time.Second {
							a.choose(j)
							a.manualPreferred = ""
							return msg("Проверенный узел выбран сразу")
						}
						a.signal()
						return msg("Приоритет сохранён. Действующий маршрут не прерывается до подтверждения нового узла.")
					}
					gen := a.generation
					a.pendingRefresh = true
					go func() {
						a.mu.Lock()
						defer a.mu.Unlock()
						a.pendingRefresh = false
						if gen != a.generation || stopped(a.done) {
							return
						}
						if e := a.apply(s); e != nil {
							a.status = e.Error()
						} else {
							a.manualPreferred = value
							a.signal()
						}
					}()
					return msg("Приоритет выбран; включится только после проверки")
				}
			}
		}
		return msg("Узел не найден")
	case "ping-nodes":
		if step == "" {
			opts := []obj{{"label": "Все сохранённые источники", "value": "all"}}
			for i, g := range a.s.Groups {
				opts = append(opts, obj{"label": fmt.Sprintf("Источник %d · %d узлов", i+1, len(g.Nodes)), "value": g.ID})
			}
			return obj{"prompt": obj{"step": "group", "type": "select", "label": "Проверить TCP-пинг узлов", "options": opts}}
		}
		if step == "group" {
			return a.startTCP(value)
		}
		return msg("Некорректный выбор")
	case "ping-services":
		return a.startServices()
	case "diagnostics":
		return a.diagnosticPage(step, value)
	case "cancel-check":
		a.cancelDiagnostic()
		a.cancelRanking()
		return msg("Проверка остановлена")
	case "status":
		all, _ := a.s.allNodes()
		inactive := 0
		for _, g := range a.s.Groups {
			if len(g.Nodes) == 0 {
				inactive++
			}
		}
		return msg(fmt.Sprintf("%s. Неактивных источников: %d. Сохранено узлов: %d. Источники: %d/%d. Узлы: %d/%d. Авто: %t", boundedText(a.status+a.currentRTT(), 100), inactive, len(all), len(a.s.Groups), maxGroups, len(a.nodes), maxNodes, a.s.Auto) + ". " + a.preferenceStatus() + "\n" + a.routeProbeSummary())
	case "connect":
		if a.s.Password == "" {
			return msg("Сначала импортируйте профиль")
		}
		return msg("Локальная SOCKS5-ссылка (не делитесь): " + (&url.URL{Scheme: "socks5", User: url.UserPassword("jarvis", a.s.Password), Host: fmt.Sprintf("127.0.0.1:%d", port)}).String())
	case "stop":
		s := clonePool(a.s)
		s.Enabled = false
		if e := writePool(a.path, s); e != nil {
			return msg("Не удалось сохранить остановку")
		}
		a.s = s
		a.halt()
		return msg("Остановлен")
	case "start":
		if a.s.Password == "" {
			return msg("Сначала импортируйте")
		}
		if a.pendingRefresh {
			return msg("Дождитесь текущей операции")
		}
		a.pendingRefresh = true
		gen := a.generation
		go func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.pendingRefresh = false
			if gen != a.generation || stopped(a.done) {
				return
			}
			s := clonePool(a.s)
			s.Enabled = true
			if e := a.apply(s); e != nil {
				a.status = e.Error()
			}
		}()
		return msg("Запуск пула")
	case "auto":
		return a.trustPanel(step, value)
	case "refresh":
		return a.queue(func() { a.refresh(true) })
	case "remove":
		if step == "" {
			opts := []obj{}
			for i, g := range a.s.Groups {
				kind := "ручной VLESS"
				if g.Source != "" {
					kind = "подписка"
				}
				opts = append(opts, obj{"label": fmt.Sprintf("%d. %s · %d узлов", i+1, kind, len(g.Nodes)), "value": g.ID})
			}
			if len(opts) == 0 {
				return msg("Нет источников")
			}
			return obj{"prompt": obj{"step": "id", "type": "select", "label": "Удалить источник", "options": opts}}
		}
		if step != "id" {
			return msg("Отменено")
		}
		if a.pendingRefresh {
			return msg("Дождитесь текущей операции")
		}
		s := clonePool(a.s)
		for i, g := range s.Groups {
			if g.ID == value {
				s.Groups = append(s.Groups[:i], s.Groups[i+1:]...)
				if len(s.Groups) == 0 {
					s.Enabled = false
				}
				a.pendingRefresh = true
				gen := a.generation
				go func() {
					a.mu.Lock()
					defer a.mu.Unlock()
					a.pendingRefresh = false
					if gen != a.generation || stopped(a.done) {
						return
					}
					if e := a.apply(s); e != nil {
						a.status = e.Error()
					}
				}()
				return msg("Удаление источника запущено")
			}
		}
		return msg("Источник уже удалён")
	case "erase":
		if step == "" {
			return prompt("confirm", "text", "Для удаления пула введите УДАЛИТЬ (профиль 0.1.2 остаётся для отката)")
		}
		if value != "УДАЛИТЬ" || step != "confirm" {
			return msg("Отменено")
		}
		s := poolState{Strict: true}
		if e := writePool(a.path, s); e != nil {
			return msg("Не удалось сохранить очистку")
		}
		a.halt()
		a.s = s
		return msg("Пул очищен")
	}
	return msg("Неизвестное действие")
}
func stopped(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
func (a *poolApp) boot() {
	a.mu.Lock()
	defer a.mu.Unlock()
	nodes, _ := a.s.nodes()
	if !stopped(a.done) && a.s.Enabled && a.s.Password != "" && len(nodes) > 0 {
		s := a.s
		if s.Auto && !s.rankingValid(a.clock()) {
			a.pendingRefresh = true
			var e error
			s, e = a.prepareRank(s)
			a.pendingRefresh = false
			if e != nil {
				return
			}
		}
		if e := a.apply(s); e != nil {
			a.status = e.Error()
		} else if a.s.Preferred != "" {
			a.manualPreferred = a.s.Preferred
		}
	}
}
func runPool(r io.Reader, w io.Writer, a *poolApp) error {
	ready := false
	defer func() { close(a.done); a.mu.Lock(); a.halt(); a.mu.Unlock() }()
	for {
		b, e := readFrame(r)
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		var req struct {
			Method string
			Params json.RawMessage
		}
		if json.Unmarshal(b, &req) != nil {
			return errBad
		}
		var result any
		switch req.Method {
		case "init":
			var p struct{ Api int }
			if ready || json.Unmarshal(req.Params, &p) != nil || p.Api != 1 {
				return errBad
			}
			ready = true
			if e := writeFrame(w, obj{"result": obj{"api": 1, "tools": []any{}}}); e != nil {
				return e
			}
			go a.boot()
			go a.watchLink()
			go a.loop()
			continue
		case "shutdown":
			return nil
		default:
			if !ready {
				return errBad
			}
			if req.Method == "panel.action" {
				var p struct{ Action, Step, Value string }
				if json.Unmarshal(req.Params, &p) != nil {
					return errBad
				}
				result = a.panel(p.Action, p.Step, p.Value)
			}
		}
		if e := writeFrame(w, obj{"result": result}); e != nil {
			return e
		}
	}
}

func diagnoseSubscription(r io.Reader, w io.Writer) error {
	b, e := io.ReadAll(io.LimitReader(r, 1025))
	if e != nil || len(b) > 1024 {
		return errLimit
	}
	raw := strings.TrimSpace(string(b))
	if !strings.HasPrefix(raw, "https://") {
		return errBad
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || !hostOK(u.Hostname()) || u.Fragment != "" {
		return errBad
	}
	id, e := deviceID("device-identity.json")
	if e != nil {
		return e
	}
	g, e := readSourceID(raw, id)
	if e != nil {
		return e
	}
	return json.NewEncoder(w).Encode(obj{"eligible_nodes": len(g.Nodes), "rejected_nodes": g.Rejected, "status": g.Issue})
}
