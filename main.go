// Secret Santa (https://github.com/h3xh0und/secret-santa): groups of names, exclusions (couples), a draw, and a pass-the-phone reveal.
// No accounts: a group is reachable only through its random 128-bit id. State is one JSON file.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed web
var webFS embed.FS

const (
	maxGroups     = 1000
	maxPeople     = 60
	maxNameLen    = 40
	maxBody       = 64 << 10
	groupLifetime = 180 * 24 * time.Hour // since the last change
	createPerHour = 60
)

type Group struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	People     []string          `json:"people"`
	Exclusions [][2]string       `json:"exclusions"`
	Draw       map[string]string `json:"draw,omitempty"`  // giver -> receiver
	Order      []string          `json:"order,omitempty"` // order in which the phone goes round
	Revealed   map[string]bool   `json:"revealed,omitempty"`
	// personal links: random token -> giver; only the giver's own link reveals their receiver
	Links   map[string]string    `json:"links,omitempty"`
	Opened  map[string]time.Time `json:"opened,omitempty"` // giver -> first time their link was revealed
	Created time.Time            `json:"created"`
	Updated time.Time            `json:"updated"`
	DrawnAt *time.Time           `json:"drawn_at,omitempty"`
}

// public view: never the draw itself
type groupView struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	People     []string    `json:"people"`
	Exclusions [][2]string `json:"exclusions"`
	Drawn      bool        `json:"drawn"`
	Order      []string    `json:"order"`
	Revealed   []string    `json:"revealed"`
	DrawnAt    *time.Time  `json:"drawn_at,omitempty"`
}

func (g *Group) view() groupView {
	v := groupView{ID: g.ID, Name: g.Name, People: g.People, Exclusions: g.Exclusions, Drawn: g.Draw != nil,
		Order: g.Order, Revealed: []string{}, DrawnAt: g.DrawnAt}
	if v.People == nil {
		v.People = []string{}
	}
	if v.Exclusions == nil {
		v.Exclusions = [][2]string{}
	}
	if v.Order == nil {
		v.Order = []string{}
	}
	for _, p := range g.Order {
		if g.Revealed[p] {
			v.Revealed = append(v.Revealed, p)
		}
	}
	return v
}

type store struct {
	mu      sync.Mutex
	path    string
	groups  map[string]*Group
	created []time.Time // creation times in the last hour, for the rate limit
}

func loadStore(path string) (*store, error) {
	s := &store{path: path, groups: map[string]*Group{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.groups); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// save writes atomically; callers hold s.mu
func (s *store) save() error {
	now := time.Now()
	for id, g := range s.groups {
		if now.Sub(g.Updated) > groupLifetime {
			delete(s.groups, id)
		}
	}
	b, err := json.Marshal(s.groups)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err)
	}
	return int(v.Int64())
}

func shuffle(xs []string) {
	for i := len(xs) - 1; i > 0; i-- {
		j := randInt(i + 1)
		xs[i], xs[j] = xs[j], xs[i]
	}
}

// draw assigns every giver a receiver: nobody draws themselves or someone they are excluded with.
// It first tries without mutual pairs (A->B and B->A), then allows them if that is impossible.
func draw(people []string, excl [][2]string) (map[string]string, error) {
	if len(people) < 2 {
		return nil, errors.New("Minstens twee namen nodig")
	}
	banned := map[[2]string]bool{}
	for _, e := range excl {
		banned[[2]string{e[0], e[1]}] = true
		banned[[2]string{e[1], e[0]}] = true
	}
	for _, noMutual := range []bool{true, false} {
		if noMutual && len(people) < 3 {
			continue
		}
		givers := append([]string(nil), people...)
		shuffle(givers)
		res := map[string]string{}
		taken := map[string]bool{}
		steps := 0
		var try func(i int) bool
		try = func(i int) bool {
			if i == len(givers) {
				return true
			}
			if steps++; steps > 200000 {
				return false
			}
			g := givers[i]
			cands := append([]string(nil), people...)
			shuffle(cands)
			for _, r := range cands {
				if r == g || taken[r] || banned[[2]string{g, r}] || (noMutual && res[r] == g) {
					continue
				}
				res[g], taken[r] = r, true
				if try(i + 1) {
					return true
				}
				delete(res, g)
				delete(taken, r)
			}
			return false
		}
		if try(0) {
			return res, nil
		}
	}
	return nil, errors.New("Onmogelijk: met deze uitsluitingen kan niet iedereen iemand trekken")
}

// ensureLinks gives every giver of a drawn group a personal link token (once per draw)
func (g *Group) ensureLinks() {
	if g.Draw == nil || len(g.Links) == len(g.Draw) {
		return
	}
	g.Links, g.Opened = map[string]string{}, map[string]time.Time{}
	for _, p := range g.Order {
		g.Links[newID()] = p
	}
}

func (g *Group) clearDraw() {
	g.Draw, g.Order, g.Revealed, g.DrawnAt, g.Links, g.Opened = nil, nil, nil, nil, nil, nil
}

var spaces = regexp.MustCompile(`\s+`)

func cleanName(s string) string {
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	if utf8.RuneCountInString(s) > maxNameLen {
		s = string([]rune(s)[:maxNameLen])
	}
	return s
}

type editReq struct {
	Name       string      `json:"name"`
	People     []string    `json:"people"`
	Exclusions [][2]string `json:"exclusions"`
}

func (r *editReq) validate() error {
	r.Name = cleanName(r.Name)
	if r.Name == "" {
		r.Name = "Secret Santa"
	}
	if len(r.People) > maxPeople {
		return fmt.Errorf("Maximum %d namen", maxPeople)
	}
	seen := map[string]bool{}
	var people []string
	for _, p := range r.People {
		p = cleanName(p)
		if p == "" {
			continue
		}
		if seen[strings.ToLower(p)] {
			return fmt.Errorf("%q staat er twee keer in", p)
		}
		seen[strings.ToLower(p)] = true
		people = append(people, p)
	}
	r.People = people
	in := map[string]bool{}
	for _, p := range people {
		in[p] = true
	}
	var excl [][2]string
	pairs := map[[2]string]bool{}
	for _, e := range r.Exclusions {
		a, b := cleanName(e[0]), cleanName(e[1])
		if a == b || !in[a] || !in[b] {
			continue
		}
		if a > b {
			a, b = b, a
		}
		if !pairs[[2]string{a, b}] {
			pairs[[2]string{a, b}] = true
			excl = append(excl, [2]string{a, b})
		}
	}
	r.Exclusions = excl
	return nil
}

type server struct {
	st      *store
	proxies []*net.IPNet // trusted reverse proxies (SANTA_TRUSTED_PROXY)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "Ongeldige aanvraag")
		return false
	}
	return true
}

// sameOrigin blocks cross-site writes (the API has no cookies, but keep others from scripting it)
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	return strings.TrimPrefix(strings.TrimPrefix(o, "https://"), "http://") == r.Host
}

// groupRef: a short, one-way reference to a group for the logs. The id itself is the key to the group, so it never
// goes into a log line.
func groupRef(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:6])
}

// clientIP: the client address behind the trusted reverse proxies (SANTA_TRUSTED_PROXY: comma-separated addresses
// or CIDRs). X-Forwarded-For is walked from the right; the first untrusted entry is the client.
func (s *server) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !s.trusted(host) {
		return host
	}
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if ip := strings.TrimSpace(parts[i]); ip != "" && !s.trusted(ip) {
			return ip
		}
	}
	return host
}

func (s *server) trusted(ip string) bool {
	addr := net.ParseIP(ip)
	if addr == nil {
		return false
	}
	for _, n := range s.proxies {
		if n.Contains(addr) {
			return true
		}
	}
	return false
}

func parseProxies(list string) []*net.IPNet {
	var out []*net.IPNet
	for _, t := range strings.Split(list, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if !strings.Contains(t, "/") {
			if strings.Contains(t, ":") {
				t += "/128"
			} else {
				t += "/32"
			}
		}
		if _, n, err := net.ParseCIDR(t); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// audit: one group action (no names in the log, only the group reference and counts)
func (s *server) audit(r *http.Request, action, typ, outcome, group string, attrs ...any) {
	if group != "" {
		attrs = append(attrs, "group", groupRef(group))
	}
	auditEvent(r, s.clientIP(r), action, "configuration", typ, outcome, "", attrs...)
}

func (s *server) create(w http.ResponseWriter, r *http.Request) {
	var req editReq
	if !decode(w, r, &req) {
		return
	}
	if err := req.validate(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.st.mu.Lock()
	defer s.st.mu.Unlock()
	now := time.Now()
	recent := s.st.created[:0]
	for _, t := range s.st.created {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	s.st.created = recent
	if len(recent) >= createPerHour || len(s.st.groups) >= maxGroups {
		s.audit(r, "group-create", "denied", "failure", "", "reason", "rate limit")
		fail(w, http.StatusTooManyRequests, "Even te druk bij de elfjes, probeer later opnieuw")
		return
	}
	g := &Group{ID: newID(), Name: req.Name, People: req.People, Exclusions: req.Exclusions, Created: now, Updated: now}
	s.st.groups[g.ID] = g
	s.st.created = append(s.st.created, now)
	if err := s.st.save(); err != nil {
		log.Print(err)
		fail(w, http.StatusInternalServerError, "Opslaan mislukt")
		return
	}
	s.audit(r, "group-create", "creation", "success", g.ID, "people", len(g.People))
	writeJSON(w, http.StatusCreated, g.view())
}

func (s *server) group(w http.ResponseWriter, r *http.Request) {
	s.st.mu.Lock()
	defer s.st.mu.Unlock()
	g := s.st.groups[r.PathValue("id")]
	if g == nil {
		s.audit(r, "group-open", "access", "failure", "", "reason", "unknown group")
		fail(w, http.StatusNotFound, "Deze groep bestaat niet (meer)")
		return
	}
	action := r.PathValue("action")
	switch {
	case r.Method == http.MethodGet && action == "":
		writeJSON(w, http.StatusOK, g.view())
		return
	case r.Method == http.MethodPut && action == "":
		var req editReq
		if !decode(w, r, &req) {
			return
		}
		if err := req.validate(); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		g.Name, g.People, g.Exclusions = req.Name, req.People, req.Exclusions
		g.clearDraw() // a changed list needs a new draw
		s.audit(r, "group-update", "change", "success", g.ID, "people", len(g.People))
	case r.Method == http.MethodPost && action == "draw":
		d, err := draw(g.People, g.Exclusions)
		if err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		now := time.Now()
		g.Draw, g.Order, g.Revealed, g.DrawnAt = d, append([]string(nil), g.People...), map[string]bool{}, &now
		g.Links, g.Opened = nil, nil
		g.ensureLinks()
		s.audit(r, "group-draw", "change", "success", g.ID, "people", len(g.People))
	case r.Method == http.MethodPost && action == "reveal":
		var req struct {
			Giver string `json:"giver"`
		}
		if !decode(w, r, &req) {
			return
		}
		recv, ok := g.Draw[req.Giver]
		if !ok {
			fail(w, http.StatusNotFound, "Onbekende Santa")
			return
		}
		g.Revealed[req.Giver] = true
		s.audit(r, "reveal", "access", "success", g.ID)
		g.Updated = time.Now()
		if err := s.st.save(); err != nil {
			log.Print(err)
		}
		writeJSON(w, http.StatusOK, map[string]any{"giver": req.Giver, "receiver": recv, "group": g.view()})
		return
	case r.Method == http.MethodGet && action == "links":
		// for the organiser: one link per name and whether it was opened, never who drew whom
		if g.Draw == nil {
			fail(w, http.StatusConflict, "Nog niet getrokken")
			return
		}
		if len(g.Links) != len(g.Draw) {
			g.ensureLinks()
			g.Updated = time.Now()
			if err := s.st.save(); err != nil {
				log.Print(err)
			}
		}
		s.audit(r, "group-links", "access", "success", g.ID)
		type link struct {
			Name   string     `json:"name"`
			Token  string     `json:"token"`
			Opened *time.Time `json:"opened,omitempty"`
		}
		byName := map[string]string{}
		for tok, p := range g.Links {
			byName[p] = tok
		}
		out := []link{}
		for _, p := range g.Order {
			l := link{Name: p, Token: byName[p]}
			if t, ok := g.Opened[p]; ok {
				l.Opened = &t
			}
			out = append(out, l)
		}
		writeJSON(w, http.StatusOK, out)
		return
	case r.Method == http.MethodPost && action == "reset":
		g.clearDraw()
		s.audit(r, "group-reset", "change", "success", g.ID)
	case r.Method == http.MethodDelete && action == "":
		delete(s.st.groups, g.ID)
		s.audit(r, "group-delete", "deletion", "success", g.ID)
		if err := s.st.save(); err != nil {
			log.Print(err)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		fail(w, http.StatusMethodNotAllowed, "Niet toegestaan")
		return
	}
	g.Updated = time.Now()
	if err := s.st.save(); err != nil {
		log.Print(err)
		fail(w, http.StatusInternalServerError, "Opslaan mislukt")
		return
	}
	writeJSON(w, http.StatusOK, g.view())
}

// linkReveal shows one giver their receiver. It is a POST on purpose: link previews (WhatsApp and the like)
// only GET the page, which never contains a name, so a preview cannot spoil it or mark the link as opened.
func (s *server) linkReveal(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	s.st.mu.Lock()
	defer s.st.mu.Unlock()
	for _, g := range s.st.groups {
		giver, ok := g.Links[tok]
		if !ok {
			continue
		}
		recv, ok := g.Draw[giver]
		if !ok {
			break
		}
		resp := map[string]any{"group": g.Name, "giver": giver, "receiver": recv}
		s.audit(r, "link-reveal", "access", "success", g.ID)
		if t, seen := g.Opened[giver]; seen {
			resp["opened_before"] = t
		} else {
			g.Opened[giver] = time.Now()
			g.Revealed[giver] = true
			g.Updated = time.Now()
			if err := s.st.save(); err != nil {
				log.Print(err)
			}
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	s.audit(r, "link-reveal", "access", "failure", "", "reason", "unknown link")
	fail(w, http.StatusNotFound, "Deze link werkt niet (meer). Vraag de organisator om een nieuwe.")
}

func secure(next http.Handler, hsts bool, clientIP func(*http.Request) string) http.Handler {
	csp := "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; font-src 'self'; " +
		"connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=63072000")
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			auditEvent(r, clientIP(r), "request-refused-origin", "web", "denied", "failure", "", "origin", r.Header.Get("Origin"))
			fail(w, http.StatusForbidden, "Andere site")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	data := flag.String("data", "/data", "data directory")
	hsts := flag.Bool("hsts", os.Getenv("SANTA_HSTS") == "1", "send Strict-Transport-Security (when no proxy adds it)")
	health := flag.Bool("healthcheck", false, "probe the local server and exit")
	flag.Parse()
	if *health {
		c := http.Client{Timeout: 3 * time.Second}
		resp, err := c.Get("http://127.0.0.1" + *addr + "/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		os.Exit(0)
	}
	setupLogging("santa")
	stopTracing := setupTracing(context.Background(), "santa")
	defer stopTracing()
	st, err := loadStore(filepath.Join(*data, "groups.json"))
	if err != nil {
		log.Fatal(err)
	}
	s := &server{st: st, proxies: parseProxies(os.Getenv("SANTA_TRUSTED_PROXY"))}
	web, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(web))
	mux := http.NewServeMux()
	// optional own background picture, e.g. a still of your favourite Christmas film
	bgPath := filepath.Join(*data, "background.jpg")
	mux.HandleFunc("GET /background.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFile(w, r, bgPath)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("POST /api/groups", s.create)
	mux.HandleFunc("/api/groups/{id}", s.group)
	mux.HandleFunc("/api/groups/{id}/{action}", s.group)
	mux.HandleFunc("POST /api/links/{token}/reveal", s.linkReveal)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, http.StatusNotFound, "Niet gevonden") })
	// /g/<id> is the app itself; the id is read by the page
	app := func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	}
	mux.HandleFunc("GET /g/{id}", app)
	mux.HandleFunc("GET /g/{id}/links", app)
	// /r/<token> is a personal link: always the same page without any name; the reveal is a POST from the page
	mux.HandleFunc("GET /r/{token}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	})
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			fail(w, http.StatusMethodNotAllowed, "Niet toegestaan")
			return
		}
		if strings.HasSuffix(r.URL.Path, ".ttf") {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	}))
	srv := &http.Server{Addr: *addr, Handler: traced(secure(mux, *hsts, s.clientIP)), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	log.Printf("santa listening on %s, %d groups", *addr, len(st.groups))
	log.Fatal(srv.ListenAndServe())
}
