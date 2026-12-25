package sites

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/Eurekaimer/yuri_scraper/internal/transport"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// One native session can have many in-flight requests, but only one owner
// may open the verification window. Waiters replay their own URL afterwards.
type yamiboVerification struct {
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

func (v *yamiboVerification) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-v.done:
		return v.err
	}
}

func (y *Yamibo) cancelVerificationLocked() {
	if v := y.verification; v != nil {
		v.cancel()
		y.verification = nil
	}
}

// Verifying reports whether the current session is paused for a site challenge.
func (y *Yamibo) Verifying() bool {
	y.mu.RLock()
	defer y.mu.RUnlock()
	return y.verification != nil || (y.browser != nil && y.browser.verifying.Load())
}

func (y *Yamibo) verify(ctx context.Context, generation uint64, rawURL string) error {
	y.mu.Lock()
	if generation != y.generation {
		y.mu.Unlock()
		return yamiboRequestError(context.Canceled)
	}
	if y.browser != nil { // A late HTTP response from before the switch.
		y.mu.Unlock()
		return nil
	}
	if pending := y.verification; pending != nil {
		y.mu.Unlock()
		return pending.wait(ctx)
	}
	verifyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	v := &yamiboVerification{done: make(chan struct{}), cancel: cancel}
	y.verification = v
	client, cookie := y.client, y.cookie
	y.mu.Unlock()

	browser, err := newYamiboBrowser(verifyCtx, y.browserHeadless)
	if err == nil {
		err = browser.attachSession(verifyCtx, y.baseURL, rawURL, client.Jar, cookie)
	}
	if err == nil {
		err = browser.solveChallenge(verifyCtx, rawURL, y.baseURL, y.limiter)
	}
	y.mu.Lock()
	if verifyCtx.Err() != nil {
		err = verifyCtx.Err()
	}
	if y.verification == v {
		y.verification = nil
		if err == nil {
			y.browser = browser
		} else if ctx.Err() == nil {
			// Don't open another window for each remaining chapter. A fresh
			// login is the explicit retry boundary after an unsuccessful check.
			y.authenticated, y.cookie = false, ""
			y.generation++
			err = &transport.PermanentError{Err: err}
		}
	}
	v.err = err
	y.mu.Unlock()
	if browser != nil && err != nil {
		browser.close()
	}
	close(v.done)
	return err
}

// Transfer only cookies applicable to this origin into the isolated window.
// The HTTP jar does not expose original flags: narrow them to host-only,
// HttpOnly session cookies. No password or external browser profile is used.
func (b *yamiboBrowser) attachSession(ctx context.Context, baseURL, rawURL string, jar http.CookieJar, cookie string) error {
	if !sameYamiboOrigin(baseURL, rawURL) {
		return yamiboBrowserError("百合会验证地址异常", "请检查帖子链接。", nil)
	}
	u, _ := url.Parse(rawURL)
	var cookies []*http.Cookie
	if cookie != "" {
		cookies, _ = http.ParseCookie(cookie)
	} else if jar != nil {
		cookies = jar.Cookies(u)
	}
	params := make([]*network.CookieParam, 0, len(cookies))
	for _, c := range cookies {
		if strings.Contains(strings.ToLower(c.Name), "nox") {
			continue
		}
		params = append(params, &network.CookieParam{Name: c.Name, Value: c.Value, URL: baseURL, Path: "/", HTTPOnly: true, Secure: u.Scheme == "https"})
	}
	if len(params) == 0 {
		return nil
	}
	op, cancel := b.operationContext(ctx, yamiboBrowserPageWait)
	defer cancel()
	if _, err := chromedp.Call(op, network.SetCookies, network.SetCookiesParams{Cookies: params}); err != nil {
		return yamiboBrowserError("无法在验证窗口恢复百合会登录", "请重新登录后重试。", nil)
	}
	return nil
}
