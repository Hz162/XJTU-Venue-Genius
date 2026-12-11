package session

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-resty/resty/v2"
)

const (
	VenueBaseURL  = "http://202.117.17.144:8080"
	VenueOAuthURL = "https://org.xjtu.edu.cn/openplatform/oauth/authorize?responseType=code&scope=user_info&appId=1659&state=1&redirectUri=http://202.117.17.144:8080/web/cas/oauth2url.html"
)

var uaList = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 Edg/130.0.0.0",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Safari/537.36",
}

type storedCookieGroup struct {
	URL     string         `json:"url"`
	Cookies []*http.Cookie `json:"cookies"`
}

type trackedCookieEntry struct {
	originURL string
	cookie    *http.Cookie
}

// persistJar wraps net/http/cookiejar.Jar to retain subpath-scoped cookies
// (such as /web JSESSIONID, /cas TGC, /openplatform JSESSIONID) and their Path
// attributes across SaveCookies / LoadCookies without persisting query secrets.
type persistJar struct {
	inner   *cookiejar.Jar
	mu      sync.RWMutex
	entries map[string]trackedCookieEntry
}

func newPersistJar() *persistJar {
	inner, _ := cookiejar.New(nil)
	return &persistJar{
		inner:   inner,
		entries: make(map[string]trackedCookieEntry),
	}
}

func defaultCookiePath(reqPath string) string {
	if reqPath == "" || reqPath[0] != '/' {
		return "/"
	}
	if reqPath == "/" {
		return "/"
	}
	lastSlash := strings.LastIndexByte(reqPath, '/')
	if lastSlash <= 0 {
		return "/"
	}
	return reqPath[:lastSlash]
}

func (p *persistJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if p.inner != nil {
		p.inner.SetCookies(u, cookies)
	}
	if u == nil || u.Scheme == "" || u.Host == "" || len(cookies) == 0 {
		return
	}

	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, c := range cookies {
		if c == nil || c.Name == "" {
			continue
		}
		effPath := c.Path
		if effPath == "" || effPath[0] != '/' {
			effPath = defaultCookiePath(u.Path)
		}
		hostKey := strings.ToLower(u.Host)
		if d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.Domain)), "."); d != "" {
			hostKey = d
		}
		key := hostKey + "\x00" + effPath + "\x00" + c.Name

		if c.MaxAge < 0 || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			delete(p.entries, key)
			continue
		}

		cp := *c
		cp.Path = effPath
		cp.Raw = ""
		cp.Unparsed = nil

		origin := (&url.URL{
			Scheme: u.Scheme,
			Host:   u.Host,
			Path:   effPath,
		}).String()

		p.entries[key] = trackedCookieEntry{
			originURL: origin,
			cookie:    &cp,
		}
	}
}

func (p *persistJar) Cookies(u *url.URL) []*http.Cookie {
	if p.inner == nil {
		return nil
	}
	return p.inner.Cookies(u)
}

func (p *persistJar) snapshot() []storedCookieGroup {
	now := time.Now()
	p.mu.RLock()
	byOrigin := make(map[string][]*http.Cookie)
	for _, e := range p.entries {
		if e.cookie == nil {
			continue
		}
		if e.cookie.MaxAge < 0 || (!e.cookie.Expires.IsZero() && !e.cookie.Expires.After(now)) {
			continue
		}
		cp := *e.cookie
		byOrigin[e.originURL] = append(byOrigin[e.originURL], &cp)
	}
	p.mu.RUnlock()

	origins := make([]string, 0, len(byOrigin))
	for orig := range byOrigin {
		origins = append(origins, orig)
	}
	sort.Strings(origins)

	groups := make([]storedCookieGroup, 0, len(origins))
	for _, orig := range origins {
		cs := byOrigin[orig]
		sort.Slice(cs, func(i, j int) bool {
			return cs[i].Name < cs[j].Name
		})
		groups = append(groups, storedCookieGroup{
			URL:     orig,
			Cookies: cs,
		})
	}
	return groups
}

type Manager struct {
	mu          sync.RWMutex
	writeMu     sync.Mutex
	configDir   string
	cookiesPath string
	client      *resty.Client
	account     string
	password    string
	fpVisitorID string
	loggedIn    bool
	epoch       atomic.Int64
}

func campusAwareProxy(req *http.Request) (*url.URL, error) {
	if explicit := strings.TrimSpace(os.Getenv("XJTU_VENUE_PROXY")); explicit != "" {
		return url.Parse(explicit)
	}
	if req != nil && req.URL != nil {
		host := strings.ToLower(strings.TrimSpace(req.URL.Hostname()))
		if host == "localhost" ||
			host == "127.0.0.1" ||
			host == "::1" ||
			strings.HasPrefix(host, "202.117.") ||
			host == "xjtu.edu.cn" ||
			strings.HasSuffix(host, ".xjtu.edu.cn") {
			return nil, nil
		}
	}
	return http.ProxyFromEnvironment(req)
}

func newRestyClient() *resty.Client {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.Proxy = campusAwareProxy

	return resty.New().
		SetTransport(tr).
		SetCookieJar(newPersistJar()).
		SetTimeout(15*time.Second).
		SetHeader("User-Agent", uaList[rand.Intn(len(uaList))]).
		SetHeader("Accept", "application/json, text/plain, */*").
		SetHeader("Accept-Language", "zh-CN,zh;q=0.9")
}

func NewManager(configDir string) *Manager {
	m := &Manager{
		configDir:   configDir,
		cookiesPath: filepath.Join(configDir, "cookies.json"),
		client:      newRestyClient(),
	}
	m.epoch.Store(1)
	return m
}

func (m *Manager) ConfigDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.configDir
}

func (m *Manager) Client() *resty.Client {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.client
}

func (m *Manager) LoginEpoch() int64 {
	return m.epoch.Load()
}

func (m *Manager) BumpEpoch() int64 {
	return m.epoch.Add(1)
}

func (m *Manager) SetCredentials(account, password string) {
	m.mu.Lock()
	m.account = strings.TrimSpace(account)
	m.password = password
	m.mu.Unlock()
}

func (m *Manager) Credentials() (string, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.account, m.password
}

func (m *Manager) Account() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.account
}

func (m *Manager) SetAccount(account string) {
	m.mu.Lock()
	m.account = strings.TrimSpace(account)
	m.mu.Unlock()
}

func (m *Manager) HasMemoryPassword() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.account != "" && m.password != ""
}

func (m *Manager) SetFpVisitorID(id string) {
	m.mu.Lock()
	m.fpVisitorID = id
	m.mu.Unlock()
}

func (m *Manager) FpVisitorID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.fpVisitorID
}

func (m *Manager) SetLoggedIn(v bool) {
	m.mu.Lock()
	m.loggedIn = v
	m.mu.Unlock()
}

func (m *Manager) IsLoggedIn() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loggedIn
}

func (m *Manager) ClearVenueCookies(venueBaseURL string) {
	base := strings.TrimRight(strings.TrimSpace(venueBaseURL), "/")
	if base == "" {
		base = VenueBaseURL
	}
	m.mu.RLock()
	jar := m.client.GetClient().Jar
	m.mu.RUnlock()
	if jar == nil {
		return
	}
	for _, p := range []string{"/", "/web", "/web/"} {
		u, err := url.Parse(base + p)
		if err != nil {
			continue
		}
		for _, c := range jar.Cookies(u) {
			for _, delPath := range []string{c.Path, p, "/web", "/web/", "/"} {
				if delPath == "" {
					continue
				}
				del := *c
				del.Value = ""
				del.Path = delPath
				del.MaxAge = -1
				del.Expires = time.Unix(1, 0)
				jar.SetCookies(u, []*http.Cookie{&del})
			}
		}
	}
}

func (m *Manager) ResetClientKeepCredentials() {
	fresh := newRestyClient()
	m.mu.Lock()
	m.loggedIn = false
	m.client = fresh
	m.mu.Unlock()
	m.BumpEpoch()
}

func (m *Manager) Clear() {
	fresh := newRestyClient()
	m.mu.Lock()
	m.account = ""
	m.password = ""
	m.loggedIn = false
	m.client = fresh
	m.mu.Unlock()
	m.BumpEpoch()

	m.writeMu.Lock()
	_ = os.Remove(m.cookiesPath)
	m.writeMu.Unlock()
}

func (m *Manager) SaveCookies() error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	m.mu.RLock()
	jar := m.client.GetClient().Jar
	m.mu.RUnlock()
	if jar == nil {
		return nil
	}

	var groups []storedCookieGroup
	if pj, ok := jar.(*persistJar); ok {
		groups = pj.snapshot()
	}

	if err := os.MkdirAll(m.configDir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(groups, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.cookiesPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, m.cookiesPath)
}

func (m *Manager) LoadCookies() error {
	raw, err := os.ReadFile(m.cookiesPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var groups []storedCookieGroup
	if err := json.Unmarshal(raw, &groups); err != nil {
		return err
	}
	m.mu.Lock()
	jar := m.client.GetClient().Jar
	for _, g := range groups {
		u, err := url.Parse(g.URL)
		if err != nil || jar == nil {
			continue
		}
		jar.SetCookies(u, g.Cookies)
	}
	m.mu.Unlock()
	return nil
}

func IsAuthFailureResponse(finalURL string, body []byte) bool {
	lowURL := strings.ToLower(finalURL)
	if strings.Contains(lowURL, "login.xjtu.edu.cn") ||
		strings.Contains(lowURL, "org.xjtu.edu.cn/openplatform/oauth") ||
		strings.Contains(lowURL, "/web/login/") ||
		strings.Contains(lowURL, "/login/pre.html") {
		return true
	}
	s := string(body)
	if strings.Contains(s, "USERNOTLOGINYET") ||
		strings.Contains(s, "login.xjtu.edu.cn/cas/login") ||
		strings.Contains(s, "/web/login/pre.html") ||
		(strings.Contains(s, `id="fm1"`) && strings.Contains(s, `name="execution"`)) {
		return true
	}
	return false
}
