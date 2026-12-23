package siteload

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/auth"
	"github.com/ryanphan07/zugzwang/internal/history"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
	_ "github.com/ryanphan07/zugzwang/internal/testflag"
	"github.com/ryanphan07/zugzwang/internal/tilt"
)

func TestSeedPlayersCanOpenTheirProfile(t *testing.T) {
	db, conn := storetest.New(t)
	ctx := context.Background()
	const players = 3
	cookies, err := Seed(ctx, conn.Config().ConnString(), players)
	if err != nil {
		t.Fatal(err)
	}
	if len(cookies) != players {
		t.Fatalf("cookies = %d, want %d", len(cookies), players)
	}

	var want []store.CellKey
	for _, c := range tilt.Cells(nil, "") {
		want = append(want, store.CellKey{SpeedClass: c.SpeedClass, Dimension: c.Dimension, Band: c.Band})
	}
	for i, value := range cookies {
		r := httptest.NewRequest(http.MethodGet, "/profile", nil)
		r.AddCookie(&http.Cookie{Name: "zz_session", Value: value})
		hash := (&auth.Cookies{}).Session(r)
		if hash == nil {
			t.Fatalf("player %d: the site does not read this cookie", i)
		}
		user, err := db.SessionUser(ctx, hash)
		if err != nil {
			t.Fatalf("player %d: %v", i, err)
		}
		if wantUser := []string{"load-00000", "load-00001", "load-00002"}[i]; user != wantUser {
			t.Errorf("player %d: user = %q, want %q", i, user, wantUser)
		}

		cells, _, err := db.Profile(ctx, user, history.SiteLichess)
		if err != nil {
			t.Fatal(err)
		}
		got := map[store.CellKey]bool{}
		for _, c := range cells {
			got[store.CellKey{SpeedClass: c.SpeedClass, Dimension: c.Dimension, Band: c.Band}] = true
			if c.Games == 0 {
				t.Errorf("player %d: cell %s/%s/%s has no games", i, c.SpeedClass, c.Dimension, c.Band)
			}
		}
		if len(cells) != len(want) || slices.ContainsFunc(want, func(k store.CellKey) bool { return !got[k] }) {
			t.Errorf("player %d: %d cells, want all %d", i, len(cells), len(want))
		}
	}
}

func TestSeedRefusesOtherDatabases(t *testing.T) {
	// A listener in place of Postgres: a refused URL must never reach it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var connections atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			c.Close()
		}
	}()
	server := "postgres://user:secretpw@" + ln.Addr().String()

	tests := []struct{ name, url string }{
		{"the site's database", server + "/zugzwang?sslmode=disable"},
		{"longer name", server + "/zz_siteload_old?sslmode=disable"},
		{"no database", server + "?sslmode=disable"},
		{"dbname overrides the path", server + "/zz_siteload?sslmode=disable&dbname=zugzwang"},
		{"not a URL", "://zz_siteload"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Seed(context.Background(), tc.url, 1)
			if err == nil {
				t.Fatal("seeded a database it must refuse")
			}
			if strings.Contains(err.Error(), "secretpw") {
				t.Errorf("error quotes the URL: %v", err)
			}
		})
	}
	if n := connections.Load(); n != 0 {
		t.Errorf("connections = %d, want 0", n)
	}
	// The listener does see an allowed name, so the count above means something.
	if _, err := Seed(context.Background(), server+"/zz_siteload?sslmode=disable", 1); err == nil {
		t.Error("a fake server cannot have been seeded")
	}
	if connections.Load() == 0 {
		t.Error("the allowed URL did not connect")
	}
}
