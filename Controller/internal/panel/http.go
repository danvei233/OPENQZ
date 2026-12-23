package panel

import (
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"io/fs"
	"net/http"
	"openqz/controller/internal/bundle"
	"openqz/controller/internal/domain/plugin"
	rt "openqz/controller/internal/runtime"
	"openqz/domain"
	"openqz/update/updater"
	"runtime"
	"strings"
)

type Gate struct{ origin string }

func NewGate(_, origin string) *Gate { return &Gate{origin: origin} }

type Server struct {
	Manager  *rt.Manager
	Updater  *updater.Manager
	HostID   int64
	Gate     *Gate
	Debug    bool
	RouterUI http.Handler
	PVEUI    http.Handler
	Shutdown func()
}

func problem(c *gin.Context, status int, e any) {
	c.AbortWithStatusJSON(status, gin.H{"error": domain.Message(fmt.Sprint(e))})
}
func result(c *gin.Context, v any, e error) {
	if e != nil {
		var conflict *plugin.ContractConflict
		if errors.As(e, &conflict) {
			c.JSON(409, gin.H{
				"error":     fmt.Sprintf("契约 %s 已由 %s 占用，请先停用该插件。", conflict.Contract, conflict.Owner),
				"code":      "contract_conflict",
				"contract":  conflict.Contract,
				"owner":     conflict.Owner,
				"candidate": conflict.Candidate,
			})
			return
		}
		n := 409
		if errors.Is(e, rt.ErrMissing) {
			n = 404
		}
		problem(c, n, e)
		return
	}
	c.JSON(200, v)
}

// TrustedEngine serves requests authenticated by the master host channel.
func (s *Server) TrustedEngine(assets fs.FS) *gin.Engine {
	g := gin.New()
	g.RedirectTrailingSlash = false
	g.RedirectFixedPath = false
	g.Use(gin.Recovery())
	_ = g.SetTrustedProxies(nil)
	g.Use(func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	})
	if s.RouterUI != nil {
		g.Any("/integrations/ikuai/*path", func(c *gin.Context) { s.RouterUI.ServeHTTP(c.Writer, c.Request) })
	}
	if s.PVEUI != nil {
		g.Any("/integrations/pve/*path", func(c *gin.Context) { s.PVEUI.ServeHTTP(c.Writer, c.Request) })
	}
	s.presentationMedia(g)
	fileServer := http.FileServer(http.FS(assets))
	g.NoRoute(func(c *gin.Context) { fileServer.ServeHTTP(c.Writer, c.Request) })
	api := g.Group("/api/v1")
	api.GET("/system-update", s.systemUpdate)
	api.POST("/system-update/check", s.systemUpdate)
	api.POST("/system-update/enroll", s.systemUpdate)
	api.PUT("/system-update/settings", s.systemUpdate)
	api.POST("/system-update/install", s.systemUpdate)
	api.POST("/system-update/rollback", s.systemUpdate)

	m := s.Manager
	s.presentationAPI(api, true)
	api.GET("/status", func(c *gin.Context) {
		c.JSON(200, gin.H{"debug": s.Debug, "platform": runtime.GOOS + "/" + runtime.GOARCH, "version": rt.CoreManifest.Version})
	})
	api.GET("/plugins", func(c *gin.Context) { c.JSON(200, m.Catalog()) })
	api.GET("/contracts", func(c *gin.Context) { c.JSON(200, m.Contracts()) })
	api.PUT("/contracts/:name", func(c *gin.Context) {
		var contract bundle.Contract
		if err := c.ShouldBindJSON(&contract); err != nil {
			problem(c, 400, err)
			return
		}
		if contract.Name != "" && contract.Name != c.Param("name") {
			problem(c, 400, "contract name differs from path")
			return
		}
		contract.Name = c.Param("name")
		result(c, gin.H{"ok": true}, m.SetContract(contract))
	})
	api.DELETE("/contracts/:name", func(c *gin.Context) {
		result(c, gin.H{"ok": true}, m.DeleteContract(c.Param("name")))
	})
	api.GET("/plugins/:pkg", func(c *gin.Context) { o, e := m.Get(c.Param("pkg")); result(c, o, e) })
	api.GET("/routes", func(c *gin.Context) { c.JSON(200, m.Routes()) })
	api.GET("/functions", func(c *gin.Context) { c.JSON(200, m.Functions()) })
	api.PUT("/plugins/:pkg/state", func(c *gin.Context) {
		var q struct {
			Enabled *bool `json:"enabled" binding:"required"`
			Cascade bool  `json:"cascade"`
		}
		if e := c.ShouldBindJSON(&q); e != nil {
			problem(c, 400, e)
			return
		}
		p := c.Param("pkg")
		var e error
		if *q.Enabled {
			e = m.Enable(p)
		} else {
			e = m.Disable(p, q.Cascade)
		}
		result(c, gin.H{"ok": true}, e)
	})
	api.PUT("/plugins/:pkg/route", func(c *gin.Context) {
		var q struct {
			Enabled *bool  `json:"enabled" binding:"required"`
			Method  string `json:"method" binding:"required"`
			Path    string `json:"path" binding:"required"`
		}
		if e := c.ShouldBindJSON(&q); e != nil {
			problem(c, 400, e)
			return
		}
		result(c, gin.H{"ok": true}, m.SetRoute(c.Param("pkg"), q.Method, q.Path, *q.Enabled))
	})
	api.GET("/plugins/:pkg/config", func(c *gin.Context) { v, e := m.Config(c.Param("pkg")); result(c, v, e) })
	api.PUT("/plugins/:pkg/config", func(c *gin.Context) {
		b, e := io.ReadAll(io.LimitReader(c.Request.Body, 65537))
		if e == nil {
			e = m.SetConfig(c.Param("pkg"), b)
		}
		var issue *rt.ConfigError
		if errors.As(e, &issue) {
			invalidConfig(c, issue)
			return
		}
		result(c, gin.H{"ok": true}, e)
	})
	api.GET("/logs", func(c *gin.Context) { c.JSON(200, m.Log.Tail()) })

	api.POST("/rescan", func(c *gin.Context) { result(c, gin.H{"ok": true}, m.Scan()) })
	api.POST("/command", func(c *gin.Context) {
		var q struct {
			Command string `json:"command" binding:"required,max=1024"`
		}
		if e := c.ShouldBindJSON(&q); e != nil {
			problem(c, 400, e)
			return
		}
		msg, e := command(m, q.Command)
		result(c, gin.H{"message": msg}, e)
	})
	api.POST("/shutdown", func(c *gin.Context) { c.JSON(202, gin.H{"message": "stopping runtime"}); go s.Shutdown() })
	return g
}
func command(m *rt.Manager, line string) (string, error) {
	w := strings.Fields(line)
	if len(w) == 1 {
		switch w[0] {
		case "help":
			return "help · status · plugins · rescan · plugin enable <pkg> · plugin disable <pkg> [--cascade] · route enable|disable <pkg> <METHOD> <path>", nil
		case "status":
			return fmt.Sprintf("runtime online · %d plugins", len(m.Catalog())), nil
		case "plugins":
			var lines []string
			for _, p := range m.Catalog() {
				lines = append(lines, p.Package+"  "+p.Status)
			}
			return strings.Join(lines, "\n"), nil
		case "rescan":
			return "catalog refreshed", m.Scan()
		}
	}
	if len(w) == 3 && w[0] == "plugin" && w[1] == "enable" {
		return "enabled " + w[2], m.Enable(w[2])
	}
	if (len(w) == 3 || (len(w) == 4 && w[3] == "--cascade")) && w[0] == "plugin" && w[1] == "disable" {
		return "disabled " + w[2], m.Disable(w[2], len(w) == 4)
	}
	if len(w) == 5 && w[0] == "route" && (w[1] == "enable" || w[1] == "disable") {
		return "updated " + w[3] + " " + w[4], m.SetRoute(w[2], strings.ToUpper(w[3]), w[4], w[1] == "enable")
	}
	return "", errors.New("unknown OPENICE command; type help")
}
