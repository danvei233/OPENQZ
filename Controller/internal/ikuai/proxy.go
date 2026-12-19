package ikuai

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var routerResourceAttribute = regexp.MustCompile(`(?i)(src|href)(\s*=\s*)(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)

type routerAsset struct {
	body        []byte
	contentType string
}

// ServeHTTP reuses the controller's authenticated router session.
func (c *Client) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loggedIn {
		if err := c.login(r.Context()); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
	}
	const route = "/integrations/ikuai"
	path := strings.TrimPrefix(r.URL.Path, route)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") {
		http.Error(w, "invalid router path", 400)
		return
	}
	target := *c.base
	target.Path, target.RawQuery = path, r.URL.RawQuery
	request, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	request.Header.Set("Content-Type", r.Header.Get("Content-Type"))
	request.Header.Set("Referer", c.base.String()+"/")
	request.Header.Set("Origin", strings.TrimSuffix(c.base.String(), "/"))
	// iKuai requires compressed static assets on some firmware versions.
	static := r.Method == http.MethodGet && strings.HasPrefix(path, "/static/")
	asset, cached := c.assets[target.String()]
	status := http.StatusOK
	if !static || !cached {
		response, err := c.http.Do(request)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer response.Body.Close()
		if response.StatusCode == 401 {
			c.expireSession()
			http.Error(w, "iKuai 会话已过期，请刷新页面", 401)
			return
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, (16<<20)+1))
		if err != nil || len(data) > 16<<20 {
			http.Error(w, "router response exceeds 16 MiB", 502)
			return
		}
		if path == "/Action/call" {
			var reply struct{ Result int }
			if json.Unmarshal(data, &reply) == nil && sessionExpired(reply.Result) {
				c.expireSession()
			}
		}
		status = response.StatusCode
		asset = routerAsset{data, response.Header.Get("Content-Type")}
		if static && status == http.StatusOK {
			if len(c.assets) >= 32 {
				c.assets = nil
			}
			if c.assets == nil {
				c.assets = make(map[string]routerAsset)
			}
			c.assets[target.String()] = asset
		}
	}
	prefix := r.Header.Get("X-OpenQZ-Panel-Prefix") + route + "/"
	origin, err := url.Parse(r.Header.Get("X-OpenQZ-Panel-Origin"))
	if err != nil || origin.Host == "" {
		http.Error(w, "missing panel origin", 400)
		return
	}
	absolute := strings.TrimSuffix(origin.String(), "/") + prefix
	data, contentType := asset.body, asset.contentType
	if strings.Contains(contentType, "text/html") {
		base, _ := json.Marshal(absolute)
		cookies, _ := json.Marshal("sess_key=openqz; username=" + url.QueryEscape(c.cfg.Username) + "; login=1")
		upstream, _ := json.Marshal(strings.TrimSuffix(c.base.String(), "/"))
		shim := fmt.Sprintf(`<base href=%s><script>(function(){
const base=%s,upstream=%s;
const map=value=>{const text=String(value);try{const url=new URL(text,upstream+'/');if(url.origin===upstream&&url.pathname.startsWith('/'))return base+url.pathname.slice(1)+url.search+url.hash;}catch{}return text;};
for(const name of ['localStorage','sessionStorage']){const store={};Object.defineProperty(window,name,{value:new Proxy({getItem:k=>store[k]??null,setItem:(k,v)=>store[k]=String(v),removeItem:k=>delete store[k],clear:()=>Object.keys(store).forEach(k=>delete store[k])},{get:(target,key)=>key in target?target[key]:store[key],set:(target,key,value)=>(store[key]=String(value),true)})});}
Object.defineProperty(document,'cookie',{get:()=>%s,set:()=>{}});
const open=XMLHttpRequest.prototype.open;XMLHttpRequest.prototype.open=function(method,address,...args){return open.call(this,method,map(address),...args);};
const fetch=window.fetch;window.fetch=(address,options)=>fetch(typeof address==='string'?map(address):address,options);
for(const [type,key] of [[HTMLScriptElement,'src'],[HTMLLinkElement,'href'],[HTMLImageElement,'src'],[HTMLAnchorElement,'href']]){const descriptor=Object.getOwnPropertyDescriptor(type.prototype,key);Object.defineProperty(type.prototype,key,{...descriptor,set(value){descriptor.set.call(this,map(value));}});}
const attribute=Element.prototype.setAttribute;Element.prototype.setAttribute=function(key,value){return attribute.call(this,key,(key==='src'||key==='href')?map(value):value);};
})();</script>`, base, base, upstream, cookies)
		html := routerResourceAttribute.ReplaceAllStringFunc(string(data), func(attribute string) string {
			parts := routerResourceAttribute.FindStringSubmatch(attribute)
			value, quote := parts[5], ""
			if parts[3] != "" {
				value, quote = parts[3], `"`
			} else if parts[4] != "" {
				value, quote = parts[4], `'`
			}
			rewritten := routerResourceURL(value, c.base, absolute)
			if rewritten == value {
				return attribute
			}
			return parts[1] + parts[2] + quote + rewritten + quote
		})
		html = strings.Replace(html, "<head>", "<head>"+shim, 1)
		data = []byte(html)
	}
	if strings.Contains(contentType, "text/css") {
		staticRoot := strings.TrimSuffix(c.base.String(), "/") + "/"
		data = []byte(strings.NewReplacer(
			"url(/", "url("+absolute,
			"url(\"/", "url(\""+absolute,
			"url('/", "url('"+absolute,
			"url("+staticRoot, "url("+absolute,
			"url(\""+staticRoot, "url(\""+absolute,
			"url('"+staticRoot, "url('"+absolute,
		).Replace(string(data)))
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Access-Control-Allow-Origin", "null")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-downloads; default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' "+absolute+"; style-src 'unsafe-inline' "+absolute+"; img-src data: blob: "+absolute+"; font-src data: "+absolute+"; connect-src "+absolute+"; base-uri "+absolute+"; form-action "+absolute)
	if static {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func routerResourceURL(value string, upstream *url.URL, proxyBase string) string {
	if strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") {
		return proxyBase + strings.TrimPrefix(value, "/")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || !strings.EqualFold(parsed.Host, upstream.Host) {
		return value
	}
	path := strings.TrimPrefix(parsed.EscapedPath(), "/")
	if parsed.RawQuery != "" {
		path += "?" + parsed.RawQuery
	}
	return proxyBase + path
}
