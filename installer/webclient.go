package main

// Minimal AmpliFi Alien stock web client.
// Ported from alien_installer/vendor/alienroot/web_client.py.

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	loginTokenRe  = regexp.MustCompile(`name=["']token["'] value=["']([0-9a-f]+)["']`)
	sessionCookie = regexp.MustCompile(`webui-session=([0-9a-f]+)`)
	pageTokenRe   = regexp.MustCompile(`name=['"]token['"] value=['"]([0-9a-f]+)['"]`)
	shortTokenRe  = regexp.MustCompile(`token=([0-9a-f]{16})`)
)

func stockHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // stock router self-signed certificate
		},
	}
}

// stockReq performs one HTTPS request against the stock web interface.
func stockReq(host, method, path, cookie string, body []byte, ctype string, timeout time.Duration) (int, map[string]string, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(string(body))
	}
	req, err := http.NewRequest(method, "https://"+host+path, reader)
	if err != nil {
		return 0, nil, nil, err
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if body != nil {
		if ctype == "" {
			ctype = "application/x-www-form-urlencoded"
		}
		req.Header.Set("Content-Type", ctype)
		req.ContentLength = int64(len(body))
	}
	resp, err := stockHTTPClient(timeout).Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, nil, err
	}
	headers := map[string]string{}
	for key, values := range resp.Header {
		lk := strings.ToLower(key)
		if lk == "set-cookie" {
			headers[lk] = strings.Join(values, ", ")
		} else if len(values) > 0 {
			headers[lk] = values[len(values)-1]
		}
	}
	return resp.StatusCode, headers, data, nil
}

func stockWebLogin(host, password string, timeout time.Duration) (string, string, error) {
	if timeout <= 0 {
		timeout = 40 * time.Second
	}
	st, _, body, err := stockReq(host, "GET", "/login.php", "", nil, "", timeout)
	if err != nil {
		return "", "", err
	}
	m := loginTokenRe.FindSubmatch(body)
	if m == nil {
		return "", "", fmt.Errorf("login: no token found (status %d, %d bytes)", st, len(body))
	}
	tok := string(m[1])
	form := url.Values{"password": {password}, "token": {tok}}.Encode()
	st, headers, body, err := stockReq(host, "POST", "/login.php", "", []byte(form), "", timeout)
	if err != nil {
		return "", "", err
	}
	m2 := sessionCookie.FindStringSubmatch(headers["set-cookie"])
	if m2 == nil {
		preview := body
		if len(preview) > 120 {
			preview = preview[:120]
		}
		return "", "", fmt.Errorf("login failed (status %d, redirect=%q)", st, string(preview))
	}
	return "webui-session=" + m2[1], tok, nil
}

func stockPageToken(host, cookie, path string, timeout time.Duration) (int, []byte, string, error) {
	st, _, body, err := stockReq(host, "GET", path, cookie, nil, "", timeout)
	if err != nil {
		return 0, nil, "", err
	}
	m := pageTokenRe.FindSubmatch(body)
	if m == nil {
		m = shortTokenRe.FindSubmatch(body)
	}
	if m == nil {
		return st, body, "", nil
	}
	return st, body, string(m[1]), nil
}

func stockRestartDHCP(host, cookie string) (bool, error) {
	st, body, tok, err := stockPageToken(host, cookie, "/beta.php", 40*time.Second)
	if err != nil {
		return false, err
	}
	if st != 200 {
		return false, fmt.Errorf("GET /beta.php returned %d", st)
	}
	if tok == "" {
		return false, fmt.Errorf("no token found on /beta.php")
	}
	form := url.Values{"token": {tok}, "do": {"restart_dhcp"}}.Encode()
	st, _, body, err = stockReq(host, "POST", "/beta.php", cookie, []byte(form), "", 40*time.Second)
	if err != nil {
		return false, err
	}
	fmt.Printf("[+] POST /beta.php do=restart_dhcp -> HTTP %d (%d bytes)\n", st, len(body))
	return st == 200, nil
}
