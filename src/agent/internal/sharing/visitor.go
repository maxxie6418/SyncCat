package sharing

import (
	"context"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type visitor struct {
	id    string
	until time.Time
}
type attempt struct {
	count int
	until time.Time
}

func (s *Service) expire(now time.Time) {
	for id, v := range s.sessions {
		if !v.until.After(now) {
			delete(s.sessions, id)
		}
	}
	for id, v := range s.failures {
		if !v.until.After(now) {
			delete(s.failures, id)
		}
	}
}
func (s *Service) lookup(id string) (policy, error) {
	var space string
	if len(id) != 43 || s.db.QueryRow("SELECT space FROM rules WHERE link=?", id).Scan(&space) != nil {
		return policy{}, ErrDenied
	}
	p, e := s.rule(space)
	if e != nil || p.Link == nil || p.Link.ID != id || p.Link.Invalid || p.Link.Expires > 0 && p.Link.Expires <= s.now().UnixMilli() {
		return policy{}, ErrDenied
	}
	return p, nil
}

func (s *Service) loginVisitor(w http.ResponseWriter, r *http.Request, p policy) error {
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	if r.ParseForm() != nil {
		return ErrInput
	}
	password := r.PostForm.Get("password")
	if len(password) > 72 {
		return ErrInput
	}
	id := p.Link.ID
	s.mu.Lock()
	now := s.now()
	s.expire(now)
	a := s.failures[id]
	if a.count >= 10 || len(s.sessions) >= 4096 {
		s.mu.Unlock()
		return ErrDenied
	}
	if a.count == 0 {
		a.until = now.Add(5 * time.Minute)
	}
	a.count++
	s.failures[id] = a
	s.mu.Unlock()
	select {
	case s.passwordSlots <- struct{}{}:
		defer func() { <-s.passwordSlots }()
	default:
		return ErrDenied
	}
	if bcrypt.CompareHashAndPassword(p.Link.Password, []byte(password)) != nil {
		return ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.lookup(id); e != nil {
		return ErrDenied
	}
	delete(s.failures, id)
	token := randomID()
	s.sessions[digest(token)] = visitor{id, now.Add(time.Hour)}
	http.SetCookie(w, &http.Cookie{Name: "synccat_visitor", Value: token, Path: "/s/" + id, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: 3600})
	return nil
}

func (s *Service) authorizedLink(ctx context.Context, id, session string) (*os.Root, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.sessions[digest(session)]
	if !ok || a.id != id || !s.now().Before(a.until) {
		return nil, ErrDenied
	}
	p, e := s.lookup(id)
	if e != nil {
		return nil, e
	}
	root, rootID, e := s.root(ctx, p.Space)
	if e != nil {
		return nil, ErrDenied
	}
	defer root.Close()
	if p.Root != rootID {
		return nil, ErrDenied
	}
	state, dir := s.checkLink(ctx, root, &p)
	if state == "waiting" {
		return nil, ErrWaiting
	}
	if dir == nil {
		return nil, ErrDenied
	}
	return dir, nil
}

type page struct {
	Title, Message, Name, Up, Key string
	Login, Pair, Listing, Waiting bool
	Items                         []Entry
}

func preview(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".md", ".csv", ".log", ".json", ".yaml", ".yml":
		return "text/plain; charset=utf-8"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif":
		return mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	}
	return ""
}
func (s *Service) visit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, e := s.lookup(id)
	if e != nil || !inScope(r.Context(), p.Space) {
		render(w, http.StatusNotFound, page{Title: "链接不可用", Message: "请联系分享人确认链接和有效期。"})
		return
	}
	if r.Method == http.MethodPost {
		e = s.loginVisitor(w, r, p)
		s.audit(p.Space, "visitor-login", e == nil)
		if e != nil {
			render(w, http.StatusForbidden, page{Login: true, Title: "输入分享密码", Message: "密码有误或尝试次数过多，请稍后再试。"})
			return
		}
		http.Redirect(w, r, "/s/"+id, http.StatusSeeOther)
		return
	}
	cookie, _ := r.Cookie("synccat_visitor")
	if cookie == nil {
		render(w, http.StatusOK, page{Login: true, Title: "输入分享密码"})
		return
	}
	dir, e := s.authorizedLink(r.Context(), id, cookie.Value)
	if errors.Is(e, ErrWaiting) {
		render(w, http.StatusOK, page{Waiting: true, Title: "等待同步", Message: "文件还没有到达服务节点，稍后刷新此链接即可。"})
		return
	}
	if e != nil {
		s.audit(p.Space, "visitor-denied", false)
		render(w, http.StatusForbidden, page{Login: true, Title: "请重新验证分享密码"})
		return
	}
	defer dir.Close()
	q := r.URL.Query()
	rel := q.Get("path")
	action := q.Get("view")
	if action == "download" || action == "preview" {
		f, info, err := regular(dir, rel)
		if err != nil {
			s.audit(p.Space, "visitor-denied", false)
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		if action == "preview" {
			kind := preview(rel)
			if kind == "" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", kind)
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		} else {
			attachment(w, rel)
		}
		s.audit(p.Space, "visitor-"+action, true)
		http.ServeContent(w, r, path.Base(rel), info.ModTime(), f)
		return
	}
	if action != "" {
		http.NotFound(w, r)
		return
	}
	items, e := list(dir, rel, false)
	s.audit(p.Space, "visitor-list", e == nil)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	v := page{Title: path.Base(p.Link.Target.Path), Listing: true, Items: items, Name: rel}
	if rel != "" {
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		v.Up = "?path=" + url.QueryEscape(parent)
	}
	render(w, http.StatusOK, v)
}

func (s *Service) pairPage(w http.ResponseWriter, r *http.Request) {
	v := page{Pair: true, Title: "绑定 AI 客户端"}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		var e error
		if e = r.ParseForm(); e == nil {
			v.Key, e = s.bind(r.Context(), strings.TrimSpace(r.PostForm.Get("invitation")))
		}
		if e != nil {
			status = http.StatusForbidden
			v.Message = "邀请码已失效，请向管理员获取新邀请。"
		} else {
			v.Title = "绑定成功"
		}
	}
	render(w, status, v)
}
func render(w http.ResponseWriter, status int, v page) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = publicPage.Execute(w, v)
}

var publicPage = template.Must(template.New("public").Funcs(template.FuncMap{
	"leaf": path.Base, "preview": preview,
}).Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · SyncCat</title>
<style>
:root{color-scheme:light dark;--bg:#f3f5f8;--card:#fff;--ink:#172033;--sub:#596579;--line:#e2e8f0;--accent:#2563eb}
@media(prefers-color-scheme:dark){:root{--bg:#090d13;--card:#161d28;--ink:#f8fafc;--sub:#b3bdce;--line:#303b4a;--accent:#79abff}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:14px/1.6 system-ui,sans-serif}
main{max-width:460px;margin:clamp(28px,10vh,100px) auto;padding:0 16px}main.files{max-width:800px}
header{display:flex;align-items:center;gap:9px;font-weight:700;font-size:18px;margin-bottom:16px}
header svg{width:28px}section{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:24px}
h1{font-size:19px;margin:0 0 16px;overflow-wrap:anywhere}p{color:var(--sub);overflow-wrap:anywhere}
input,textarea,button{font:inherit;border-radius:6px;padding:9px 12px;border:1px solid var(--line)}
input,textarea{display:block;width:100%;color:inherit;background:var(--bg);margin:8px 0 14px}
textarea{font:13px/1.5 monospace;resize:vertical}button{background:#2563eb;color:white;cursor:pointer;width:100%}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}ul{list-style:none;margin:12px 0 0;padding:0}
li{display:flex;gap:16px;align-items:center;border-top:1px solid var(--line);padding:12px 0}
li>:first-child{flex:1;min-width:0;overflow-wrap:anywhere}li>a{flex-shrink:0}small{font-weight:400;font-size:12px;color:var(--sub);margin-left:auto}
</style></head><body><main {{if .Listing}}class="files"{{end}}>
<header><svg aria-hidden="true" viewBox="0 0 32 32" fill="none" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"><path stroke="currentColor" d="M14 27C3 27 3 19 4 14L4 5 11 9H16"/><path stroke="#3b82f6" d="M16 9H21L28 5 28 14Q31 25 19 27"/></svg>SyncCat{{if .Listing}}<small>只读分享</small>{{end}}</header>
<section><h1>{{.Title}}</h1>{{if .Message}}<p>{{.Message}}</p>{{end}}
{{if .Login}}<form method="post"><input required autofocus aria-label="分享密码" name="password" type="password" autocomplete="current-password" placeholder="分享密码"><button>查看文件</button></form>{{end}}
{{if .Pair}}{{if .Key}}<p>请将此凭据保存到对应客户端。关闭页面后无法再次查看。</p><textarea readonly rows="5" aria-label="应用凭据">{{.Key}}</textarea><p>在此域名下连接 <code>/mcp</code>，使用 Bearer 凭据。</p>
{{else}}<form method="post"><label>一次性邀请码<input required name="invitation" type="password" autocomplete="off"></label><button>确认绑定</button></form>{{end}}{{end}}
{{if .Waiting}}<a href="?">刷新</a>{{end}}
{{if .Listing}}{{if .Up}}<p><a href="{{.Up}}">上一级</a> / {{.Name}}</p>{{end}}
<ul>{{range .Items}}<li>{{if .Directory}}<a href="?path={{.Path}}">{{leaf .Path}} /</a>{{else}}<span>{{leaf .Path}}</span>{{if preview .Path}}<a href="?view=preview&amp;path={{.Path}}" target="_blank" rel="noreferrer">预览</a>{{end}}<a href="?view=download&amp;path={{.Path}}">下载</a>{{end}}</li>{{else}}<li>此目录中暂无文件</li>{{end}}</ul>{{end}}
</section></main></body></html>`))
