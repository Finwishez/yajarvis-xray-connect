// SPDX-License-Identifier: MIT
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/xtls/xray-core/core"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

type obj = map[string]any
type saved struct {
	URI      string `json:"vless"`
	Password string `json:"password"`
	Enabled  bool   `json:"enabled"`
}
type app struct {
	mu      sync.Mutex
	path    string
	s       saved
	svc     *core.Instance
	choices []string
	expires time.Time
	status  string
	done    chan struct{}
}

func stateFile(p string, s saved) error {
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(p), ".xc-")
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
		e = os.Rename(f.Name(), p)
	}
	return e
}
func newApp(path string) *app {
	a := &app{path: path, done: make(chan struct{}), status: "Не настроен"}
	f, e := os.Open(path)
	if e == nil {
		var s saved
		d := json.NewDecoder(io.LimitReader(f, 8193))
		if d.Decode(&s) == nil && len(s.Password) == 32 {
			if _, e = parse(s.URI); e == nil {
				a.s = s
				a.status = "Остановлен"
			}
		}
		f.Close()
	}
	return a
}
func available() int {
	b, e := os.ReadFile("/proc/meminfo")
	if e != nil {
		return -1
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "MemAvailable:") {
			v := strings.Fields(l)
			if len(v) > 1 {
				n, _ := strconv.Atoi(v[1])
				return n
			}
		}
	}
	return -1
}
func (a *app) stop() {
	if a.svc != nil {
		a.svc.Close()
		a.svc = nil
	}
	a.status = "Остановлен"
}
func (a *app) start(s saved) error {
	p, e := parse(s.URI)
	if e != nil {
		return e
	}
	if s.Password == "" {
		return errBad
	}
	if n := available(); n >= 0 && n < 42*1024 {
		return errors.New("Недостаточно свободной памяти для безопасного старта (нужно 42 МиБ)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ips, e := addresses(ctx, p.Host)
	if e != nil {
		return e
	}
	if p.Transport == "websocket" || p.Transport == "splithttp" {
		if p.Q.Get("host") == "" {
			p.Q.Set("host", p.Host)
		}
	}
	p.Host = ips[0].String()
	a.stop()
	srv, e := launch(p, s.Password)
	if e != nil {
		return e
	}
	a.svc = srv
	a.status = "Локальный SOCKS5 запущен (доступность сервиса ещё не проверена)"
	return nil
}
func (a *app) install(u string) error {
	s := saved{URI: u, Password: a.s.Password, Enabled: true}
	if s.Password == "" {
		var rnd [24]byte
		if _, e := rand.Read(rnd[:]); e != nil {
			return errors.New("Генератор паролей недоступен")
		}
		s.Password = base64.RawURLEncoding.EncodeToString(rnd[:])
	}
	old := a.s
	was := a.svc != nil
	if e := a.start(s); e != nil {
		if was && a.svc == nil {
			_ = a.start(old)
		}
		return e
	}
	if e := stateFile(a.path, s); e != nil {
		a.stop()
		if was {
			_ = a.start(old)
		}
		return errors.New("Профиль не сохранён; изменения отменены")
	}
	a.s = s
	return nil
}
func (a *app) restore() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.s.Enabled {
		if e := a.start(a.s); e != nil {
			a.status = e.Error()
		}
	}
}
func (a *app) watch() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	low := 0
	for {
		select {
		case <-a.done:
			return
		case <-t.C:
			n := available()
			a.mu.Lock()
			if a.svc != nil && n >= 0 && n < 16*1024 {
				low++
			} else {
				low = 0
			}
			if low >= 2 {
				a.stop()
				a.s.Enabled = false
				_ = stateFile(a.path, a.s)
				a.status = "Остановлен: мало памяти на Станции"
				low = 0
			}
			if len(a.choices) > 0 && time.Now().After(a.expires) {
				a.choices = nil
			}
			a.mu.Unlock()
		}
	}
}
func prompt(step, kind, label string) obj {
	return obj{"prompt": obj{"step": step, "type": kind, "label": label}}
}
func boundedText(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
func msg(s string) obj { return obj{"message": boundedText(s, 500)} }
func (a *app) action(action, step, value string) obj {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch action {
	case "import":
		if step == "" {
			return prompt("source", "password", "Вставьте VLESS-ссылку или стандартную HTTPS-подписку")
		}
		if step == "source" {
			a.choices = nil
			var e error
			src := strings.TrimSpace(value)
			if strings.HasPrefix(src, "https://") {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				src, e = fetch(ctx, src)
				if e != nil {
					return msg(e.Error())
				}
			}
			rows, e := entries(src)
			if e != nil {
				return msg(e.Error())
			}
			if len(rows) == 1 {
				if e = a.install(rows[0]); e != nil {
					return msg(e.Error())
				}
				return msg("Сохранено. Нажмите «Локальная ссылка» и добавьте её в официальный VPN.")
			}
			a.choices = rows
			a.expires = time.Now().Add(5 * time.Minute)
			list := []obj{}
			for i, s := range rows {
				p, _ := parse(s)
				list = append(list, obj{"label": fmt.Sprintf("%d. %s · %s · %s", i+1, p.Transport, p.Security, short(p.Host, 60)), "value": strconv.Itoa(i)})
			}
			return obj{"prompt": obj{"step": "node", "type": "select", "label": "Выберите узел (5 минут)", "options": list}}
		}
		if step == "node" {
			i, e := strconv.Atoi(value)
			if e != nil || i < 0 || i >= len(a.choices) || time.Now().After(a.expires) {
				return msg("Список устарел, повторите импорт")
			}
			s := a.choices[i]
			a.choices = nil
			if e = a.install(s); e != nil {
				return msg(e.Error())
			}
			return msg("Узел сохранён, локальный прокси запущен.")
		}
	case "status":
		return msg(a.status)
	case "connect":
		if a.s.URI == "" {
			return msg("Сначала импортируйте профиль")
		}
		return msg("Только для поля SOCKS5 официального VPN, не делитесь этой ссылкой: " + (&url.URL{Scheme: "socks5", User: url.UserPassword("jarvis", a.s.Password), Host: fmt.Sprintf("127.0.0.1:%d", port)}).String())
	case "stop":
		if a.s.URI == "" {
			return msg("Профиль не задан")
		}
		s := a.s
		s.Enabled = false
		if stateFile(a.path, s) != nil {
			return msg("Ошибка сохранения. Отключите плагин в панели")
		}
		a.s = s
		a.stop()
		return msg("Остановлен; после перезагрузки не запустится")
	case "start":
		if a.s.URI == "" {
			return msg("Сначала импортируйте профиль")
		}
		if a.svc != nil {
			return msg(a.status)
		}
		if e := a.install(a.s.URI); e != nil {
			return msg(e.Error())
		}
		return msg(a.status)
	case "erase":
		if step == "" {
			return prompt("confirm", "text", "Для удаления локального профиля введите УДАЛИТЬ")
		}
		if step != "confirm" || value != "УДАЛИТЬ" {
			return msg("Отменено")
		}
		if e := os.Remove(a.path); e != nil && !os.IsNotExist(e) {
			return msg("Ошибка удаления файла")
		}
		a.stop()
		a.s = saved{}
		a.choices = nil
		return msg("Профиль и локальный пароль удалены")
	}
	return msg("Неизвестное действие")
}
func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
func readFrame(r io.Reader) ([]byte, error) {
	var n uint32
	if e := binary.Read(r, binary.LittleEndian, &n); e != nil {
		return nil, e
	}
	if n == 0 || n > 65536 {
		return nil, errors.New("frame")
	}
	b := make([]byte, n)
	_, e := io.ReadFull(r, b)
	return b, e
}
func writeFrame(w io.Writer, o any) error {
	b, e := json.Marshal(o)
	if e != nil {
		return e
	}
	var buf bytes.Buffer
	binary.Write(&buf, binary.LittleEndian, uint32(len(b)))
	buf.Write(b)
	_, e = w.Write(buf.Bytes())
	return e
}
func run(r io.Reader, w io.Writer, a *app) error {
	ready := false
	defer func() { close(a.done); a.mu.Lock(); a.stop(); a.mu.Unlock() }()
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
			result = obj{"api": 1, "tools": []any{}}
			if e := writeFrame(w, obj{"result": result}); e != nil {
				return e
			}
			go a.restore()
			go a.watch()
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
				result = a.action(p.Action, p.Step, p.Value)
			}
		}
		if e := writeFrame(w, obj{"result": result}); e != nil {
			return e
		}
	}
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--diagnose-register-stdin" {
		if e := diagnoseSubscription(os.Stdin, os.Stdout); e != nil {
			_ = json.NewEncoder(os.Stdout).Encode(obj{"working_nodes": 0, "status": "Проверка не выполнена"})
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		os.Exit(2)
	}
	runtime.GOMAXPROCS(2)
	debug.SetMemoryLimit(32 << 20)
	debug.SetGCPercent(60)
	if e := runPool(os.Stdin, os.Stdout, newPool("pool.json")); e != nil {
		os.Exit(1)
	}
}
