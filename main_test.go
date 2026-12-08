package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestDrawRespectsExclusions(t *testing.T) {
	people := []string{"Anna", "Bert", "Carla", "Dirk", "Eva", "Fien"}
	excl := [][2]string{{"Anna", "Bert"}, {"Carla", "Dirk"}, {"Eva", "Fien"}}
	for i := 0; i < 500; i++ {
		d, err := draw(people, excl)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for g, r := range d {
			if g == r {
				t.Fatalf("%s drew themselves", g)
			}
			for _, e := range excl {
				if (e[0] == g && e[1] == r) || (e[1] == g && e[0] == r) {
					t.Fatalf("%s drew excluded %s", g, r)
				}
			}
			if d[r] == g {
				t.Fatalf("mutual pair %s <-> %s", g, r)
			}
			got[r] = true
		}
		if len(d) != len(people) || len(got) != len(people) {
			t.Fatalf("not a permutation: %v", d)
		}
	}
}

func TestDrawImpossible(t *testing.T) {
	if _, err := draw([]string{"Anna", "Bert"}, [][2]string{{"Anna", "Bert"}}); err == nil {
		t.Fatal("expected an error")
	}
	if d, err := draw([]string{"Anna", "Bert"}, nil); err != nil || d["Anna"] != "Bert" {
		t.Fatalf("two people: %v %v", d, err)
	}
}

func TestPersonalLinks(t *testing.T) {
	st, err := loadStore(filepath.Join(t.TempDir(), "groups.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &server{st: st}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/groups", s.create)
	mux.HandleFunc("/api/groups/{id}", s.group)
	mux.HandleFunc("/api/groups/{id}/{action}", s.group)
	mux.HandleFunc("POST /api/links/{token}/reveal", s.linkReveal)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	rec := do("POST", "/api/groups", `{"name":"Test","people":["Anna","Bert","Carla","Dirk"]}`)
	var g groupView
	json.Unmarshal(rec.Body.Bytes(), &g)
	if rec = do("POST", "/api/groups/"+g.ID+"/draw", ""); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "links") {
		t.Fatal("group view leaks link tokens")
	}
	rec = do("GET", "/api/groups/"+g.ID+"/links", "")
	var links []struct {
		Name, Token string
		Opened      *string
	}
	json.Unmarshal(rec.Body.Bytes(), &links)
	if len(links) != 4 {
		t.Fatalf("want 4 links, got %s", rec.Body.String())
	}
	for _, l := range links {
		if len(l.Token) < 20 || l.Opened != nil {
			t.Fatalf("bad link %+v", l)
		}
	}
	want := st.groups[g.ID].Draw
	for _, l := range links {
		rec = do("POST", "/api/links/"+l.Token+"/reveal", "")
		var r map[string]any
		json.Unmarshal(rec.Body.Bytes(), &r)
		if r["giver"] != l.Name || r["receiver"] != want[l.Name] || r["opened_before"] != nil {
			t.Fatalf("reveal for %s: %v", l.Name, r)
		}
		rec = do("POST", "/api/links/"+l.Token+"/reveal", "")
		json.Unmarshal(rec.Body.Bytes(), &r)
		if r["opened_before"] == nil {
			t.Fatalf("second open of %s not flagged", l.Name)
		}
	}
	if rec = do("POST", "/api/links/nonexistenttokenxxxxx/reveal", ""); rec.Code != 404 {
		t.Fatalf("unknown token: %d", rec.Code)
	}
	old := links[0].Token
	do("POST", "/api/groups/"+g.ID+"/reset", "")
	if rec = do("POST", "/api/links/"+old+"/reveal", ""); rec.Code != 404 {
		t.Fatal("link survived a reset")
	}
}
