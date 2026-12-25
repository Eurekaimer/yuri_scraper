package sites

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestYamiboChallengeRejectsForeignURLAndWrongPost(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, other.URL, 302)
			return
		}
		fmt.Fprint(w, `<div class="pcb"><div id="postmessage_7">这个楼层不是请求的章节，不应当误抓并写入成功缓存。</div></div>`)
	}))
	defer server.Close()
	y := NewYamibo()
	y.baseURL, y.limiter = server.URL+"/", rate.NewLimiter(rate.Inf, 1)
	y.SetCookie("discuz_auth=fixture")
	for _, u := range []string{other.URL, server.URL + "/redirect", server.URL + "/?pid=8"} {
		if content, err := y.GetChapterContent(t.Context(), u); err == nil || content != "" {
			t.Fatalf("accepted unrelated content: %s", content)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("authenticated request left the forum")
	}
}

func TestYamiboVerificationWaitIsCancelable(t *testing.T) {
	y := NewYamibo()
	y.SetCookie("session=fixture")
	ctx, cancel := context.WithCancel(t.Context())
	v := &yamiboVerification{done: make(chan struct{}), cancel: cancel}
	y.verification = v
	waiter, stop := context.WithCancel(t.Context())
	stop()
	if !errors.Is(v.wait(waiter), context.Canceled) || ctx.Err() != nil {
		t.Fatal("a canceled waiter canceled the shared verification")
	}
	y.SetCookie("session=replacement")
	if ctx.Err() == nil || y.Verifying() || !y.IsAuthenticated() {
		t.Fatal("changing sessions did not retire the old challenge")
	}
}

// An opt-in local browser fixture. No real forum account or URL is used.
func TestYamiboConcurrentDownloadChallenge(t *testing.T) {
	if os.Getenv("YURISCRAPER_BROWSER_TEST") != "1" {
		t.Skip("requires an installed browser")
	}
	if _, err := findYamiboBrowser(); err != nil {
		t.Skip("no supported browser installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const count = 4
	var blocked, windows, reads atomic.Int32
	batch, prompt, release := make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	var verified atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/member.php":
			if r.Method == "GET" {
				fmt.Fprint(w, `<form id="loginform" action="/member.php?mod=logging&amp;action=login"><input name="formhash" value="abc123"></form>`)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "discuz_auth", Value: "local", HttpOnly: true, Path: "/"})
			return
		case "/home.php":
			fmt.Fprint(w, "alice")
			return
		case "/continue":
			select {
			case prompt <- struct{}{}:
			default:
			}
			select {
			case <-release:
				verified.Store(true)
			case <-r.Context().Done():
			}
			return
		case "/forum.php":
		default:
			http.NotFound(w, r)
			return
		}
		if c, err := r.Cookie("discuz_auth"); err != nil || c.Value != "local" {
			http.Error(w, "lost session", 401)
			return
		}
		if r.Header.Get("Sec-Fetch-Mode") == "" {
			if blocked.Add(1) == count {
				close(batch)
			}
			select {
			case <-batch:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Server", "BAIDU_WAF")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !verified.Load() {
			windows.Add(1)
			fmt.Fprint(w, `<p>Local verification fixture</p><script>fetch('/continue').then(() => location.reload())</script>`)
			return
		}
		if r.Header.Get("Sec-Fetch-Mode") != "navigate" {
			reads.Add(1)
		}
		id := r.URL.Query().Get("pid")
		fmt.Fprintf(w, `<div id="postlist"><div id="postmessage_%s">第%s章：这是在同一登录会话完成本地验证后才能看到的正文。</div></div>`, id, id)
	}))
	defer server.Close()
	y := newYamiboBrowserTestSite(server)
	y.browserHeadless = os.Getenv("YURISCRAPER_TEST_VISIBLE") != "1"
	defer y.Close()
	if err := y.Login(ctx, "alice", "local"); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, count)
	for i := range count {
		go func() {
			text, err := y.GetChapterContent(ctx, fmt.Sprintf("%s/forum.php?pid=%d", server.URL, i+1))
			if err == nil && !strings.Contains(text, fmt.Sprintf("第%d章", i+1)) {
				err = errors.New("wrong chapter")
			}
			results <- err
		}()
	}
	select {
	case <-prompt:
	case err := <-results:
		t.Fatalf("returned before verification: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !y.Verifying() || reads.Load() != 0 {
		t.Error("requests not paused for human verification")
	}
	close(release)
	for range count {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if blocked.Load() != count || windows.Load() != 1 || reads.Load() != count || y.Verifying() || !y.IsAuthenticated() || y.MaxRequestsPerSecond() > 1 || y.MaxConcurrency() != 1 {
		t.Fatalf("blocked=%d windows=%d resumed=%d, authenticated=%v", blocked.Load(), windows.Load(), reads.Load(), y.IsAuthenticated())
	}
}
