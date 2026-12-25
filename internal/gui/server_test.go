package gui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Eurekaimer/yuri_scraper/internal/app"
	"github.com/Eurekaimer/yuri_scraper/internal/library"
	"github.com/Eurekaimer/yuri_scraper/internal/search/sites"
	"github.com/Eurekaimer/yuri_scraper/internal/store"
)

func TestPrivateGUIRecovery(t *testing.T) {
	var good, missing atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/book":
			fmt.Fprint(w, `<h1 class="article-title">测试作品_作者</h1><li class="mulu"><a href="/a">第一章</a><a href="/b">第二章</a></li>`)
		case "/a":
			good.Add(1)
			fmt.Fprint(w, `<div id="nr1">第一章 这是第一章的正文，应该只请求一次。</div>`)
		case "/b":
			if missing.Add(1) == 1 {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `<div id="nr1">第二章 这是回填之后的第二章正文。</div>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	cfg := store.DefaultConfig()
	cfg.OutputDir, cfg.RateLimit, cfg.Format = t.TempDir(), 20, "txt"
	s, err := app.NewWithBaseURL(cfg, sites.Source52Shuku, site.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	const host = "127.0.0.1:4321"
	h := handler(ctx, s, host, "private")
	call := func(path, body, auth, origin string, want int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "http://"+host+"/api/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", auth)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const token = "Bearer private"
	call("library", "", "", "", 401)
	call("login", `{}`, token, "https://foreign.invalid", 403)
	call("download", `{"source":"52shuku","url":"https://foreign.invalid/"}`, token, "", 400)
	call("download", fmt.Sprintf(`{"source":"52shuku","url":%q}`, site.URL+"/book"), token, "http://"+host, 200)
	if err := s.Wait(ctx); err != nil || s.Snapshot().State != "partial" {
		t.Fatalf("initial download: %+v %v", s.Snapshot(), err)
	}
	var books []library.Entry
	if err := json.Unmarshal([]byte(call("library", "", token, "", 200)), &books); err != nil || len(books) != 1 {
		t.Fatalf("library: %v %v", books, err)
	}
	call("retry", fmt.Sprintf(`{"id":%q}`, books[0].ID), token, "", 200)
	if err := s.Wait(ctx); err != nil || s.Snapshot().State != "completed" || s.Snapshot().Cached != 1 || good.Load() != 1 || missing.Load() != 2 {
		t.Fatalf("recovery: %+v %v, requests %d/%d", s.Snapshot(), err, good.Load(), missing.Load())
	}
}
