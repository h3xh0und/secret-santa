package main

import "testing"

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
