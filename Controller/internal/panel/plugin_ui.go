package panel

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"openqz/domain"

	"openqz/controller/internal/bundle"
	rt "openqz/controller/internal/runtime"
)

//go:embed plugin_frame.mjs
var frameScript []byte

//go:embed plugin_frame.css
var frameCSS []byte

var revisionToken = regexp.MustCompile(`^[a-f0-9]{64}$`)
var pluginPackage = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)
var frameDoc = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title><link rel="stylesheet" href="_openice.css"><script type="module" src="_openice.mjs"></script></head>
<body><main id="plugin-root" data-entry="{{.Entry}}" data-module="{{.Module}}" data-origin="{{.Origin}}"><p role="status">正在加载插件页面…</p></main></body></html>`))

func (s *Server) presentationMedia(g *gin.Engine) {
	g.GET("/plugin-media/:pkg/:digest", func(c *gin.Context) {
		key := c.Param("digest")
		if !revisionToken.MatchString(key) {
			c.Status(404)
			return
		}
		data, e := s.Manager.Logo(c.Param("pkg"), key)
		if e != nil {
			c.Status(404)
			return
		}
		serveLogo(c, key, data)
	})
	g.GET("/plugin-ui/:pkg/:rev/*asset", s.servePluginUI)
}

func serveLogo(c *gin.Context, key string, data []byte) {
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	c.Header("ETag", `"`+key+`"`)
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(c.Writer, c.Request, "logo.png", time.Time{}, bytes.NewReader(data))
}

func (s *Server) servePluginUI(c *gin.Context) {
	pkg, rev := c.Param("pkg"), c.Param("rev")
	if !pluginPackage.MatchString(pkg) || !revisionToken.MatchString(rev) {
		c.Status(404)
		return
	}
	view, e := s.Manager.Get(pkg)
	if e != nil || view.WebRevision != rev {
		c.Status(404)
		return
	}
	name := strings.TrimPrefix(c.Param("asset"), "/")
	var id, pagePath string
	if remainder, ok := strings.CutPrefix(name, "_openice-pages/"); ok {
		var hasTail bool
		id, name, hasTail = strings.Cut(remainder, "/")
		if !hasTail || id == "" {
			c.Status(404)
			return
		}
		pagePath = "_openice-pages/" + id + "/"
	}
	page, ok := view.WebPageByID(id)
	if !ok {
		c.Status(404)
		return
	}
	origin := s.Gate.origin
	prefix := ""
	if v := c.GetHeader("X-OpenQZ-Panel-Origin"); v != "" {
		origin = v
		prefix = c.GetHeader("X-OpenQZ-Panel-Prefix")
	}
	root := origin + prefix + "/plugin-ui/" + pkg + "/" + rev + "/" + pagePath
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	policy := fmt.Sprintf("default-src 'none'; script-src %s; style-src %s 'unsafe-inline'; img-src %s data:; font-src %s; connect-src 'none'; frame-ancestors %s; base-uri 'none'; form-action 'none'; sandbox allow-scripts", root, root, root, root, origin)
	c.Header("Content-Security-Policy", policy)
	switch name {
	case "_openice.html":
		var buf bytes.Buffer
		if e = frameDoc.Execute(&buf, struct{ Title, Entry, Module, Origin string }{page.Title, "./" + page.Entry, page.Module, origin}); e != nil {
			c.Status(500)
			return
		}
		c.Data(200, "text/html; charset=utf-8", buf.Bytes())
	case "_openice.mjs", "_openice.css":
		c.Header("Access-Control-Allow-Origin", "null")
		if name == "_openice.mjs" {
			c.Data(200, "text/javascript; charset=utf-8", frameScript)
		} else {
			c.Data(200, "text/css; charset=utf-8", frameCSS)
		}
	default:
		body, e := s.Manager.WebFile(pkg, rev, name)
		if e != nil {
			c.Status(404)
			return
		}
		c.Header("Access-Control-Allow-Origin", "null")
		c.Header("ETag", `"`+rev+`"`)
		c.Header("Cache-Control", "private, max-age=31536000, immutable")
		c.Data(200, bundle.AssetType(name), body)
	}
}

func (s *Server) presentationAPI(api *gin.RouterGroup, local bool) {
	m := s.Manager
	api.PUT("/plugins/:pkg/logo", func(c *gin.Context) {
		body, e := io.ReadAll(io.LimitReader(c.Request.Body, bundle.MaxLogo+1))
		if e != nil {
			problem(c, 400, e)
			return
		}
		if len(body) > bundle.MaxLogo {
			problem(c, 413, "logo exceeds 512 KiB")
			return
		}
		key, e := m.SetLogo(c.Param("pkg"), body)
		result(c, gin.H{"logo_digest": key}, e)
	})
	api.GET("/plugins/:pkg/logo/:digest", func(c *gin.Context) {
		key := c.Param("digest")
		b, e := m.Logo(c.Param("pkg"), key)
		if e != nil {
			result(c, nil, e)
			return
		}
		serveLogo(c, key, b)
	})
	if !local {
		return
	}
	api.PUT("/plugins/:pkg/pin", func(c *gin.Context) {
		var q struct {
			Pinned *bool `json:"pinned" binding:"required"`
		}
		if e := c.ShouldBindJSON(&q); e != nil {
			problem(c, 400, e)
			return
		}
		result(c, gin.H{"ok": true}, m.Pin(c.Param("pkg"), *q.Pinned))
	})
	api.POST("/plugins/:pkg/web-call", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 70<<10)
		var q struct {
			Revision string          `json:"revision" binding:"required,len=64"`
			Page     string          `json:"page" binding:"max=40"`
			Function string          `json:"function" binding:"required,max=96"`
			Input    json.RawMessage `json:"input"`
		}
		if e := c.ShouldBindJSON(&q); e != nil {
			problem(c, 400, e)
			return
		}
		data, e := m.CallWeb(c.Request.Context(), c.Param("pkg"), q.Revision, q.Page, q.Function, q.Input)
		result(c, data, e)
	})
}

func invalidConfig(c *gin.Context, e *rt.ConfigError) {
	reason := domain.Message(e.Reason)
	c.JSON(422, gin.H{"error": "插件配置有误：" + reason, "field": e.Field, "reason": reason})
}
