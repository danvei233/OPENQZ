package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
)

var validID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`).MatchString

type options map[string]string

func parse(c command, args []string) (options, error) {
	o := options{}
	bad := fmt.Errorf("参数有误，请查看 oqc %s --help", c.path)
	if strings.HasPrefix(c.usage, "<ID>") {
		if len(args) == 0 || !validID(args[0]) {
			return nil, bad
		}
		o["id"] = args[0]
		args = args[1:]
	}
	for len(args) > 0 {
		key := args[0]
		args = args[1:]
		if !strings.HasPrefix(key, "--") || !strings.Contains(" "+strings.ReplaceAll(c.usage, "[", " ")+" ", " "+key+" ") {
			return nil, bad
		}
		key = key[2:]
		if _, ok := o[key]; ok {
			return nil, bad
		}
		if key == "yes" {
			o[key] = "yes"
			continue
		}
		if len(args) == 0 || strings.HasPrefix(args[0], "--") || strings.TrimSpace(args[0]) == "" {
			return nil, bad
		}
		o[key] = args[0]
		args = args[1:]
	}
	if strings.Contains(c.usage, "--yes") && o["yes"] == "" {
		return nil, errors.New("此操作需要 --yes 确认")
	}
	if c.path == "" || c.usage == "<子命令>" {
		return nil, bad
	}
	if strings.HasSuffix(c.path, " update") && len(o) < 2 {
		return nil, bad
	}
	if !strings.HasSuffix(c.path, " update") {
		for _, k := range strings.Fields(strings.Split(c.usage, "[")[0]) {
			if strings.HasPrefix(k, "--") && o[k[2:]] == "" {
				return nil, bad
			}
		}
	}
	return o, nil
}
func (a *client) execute(path string, o options, info object) (any, error) {
	get := func(p string) (any, error) { return a.call("GET", p, nil) }
	switch path {
	case "login", "logout":
		return info, nil
	case "info":
		return get("?view=snapshot")
	case "getstatus":
		return get("")
	case "tasks", "monitor":
		return get("/" + path)
	case "start", "stop", "restart", "poweroff":
		return a.call("POST", "/actions", object{"action": path})
	case "password":
		p := os.Getenv("OQC_NEW_PASSWORD")
		if p == "" {
			var err error
			p, err = secret("新系统密码 OQC_NEW_PASSWORD")
			if err != nil {
				return nil, err
			}
		}
		return a.call("POST", "/system-password", object{"password": p})
	case "shell":
		return nil, a.shell()
	case "guest status":
		return get("/guest")
	case "guest get":
		return get("/guest/failover")
	case "guest grow-root":
		return a.call("POST", "/guest/grow-root", object{"confirm": true})
	case "guest reset":
		return a.call("PUT", "/guest/failover", object{"mode": "disabled", "ports": "remote"})
	case "guest set":
		body := object{"mode": o["mode"], "ports": o["ports"], "probeTarget": o["probe"]}
		if v := o["active"]; v != "" {
			if o["mode"] != "manual" || (v != "true" && v != "false") {
				return nil, errors.New("manual 模式可指定 --active true|false")
			}
			body["active"] = v == "true"
		}
		return a.call("PUT", "/guest/failover", body)
	case "port available":
		return get("/network/ports/available?limit=5&keyword=" + url.QueryEscape(o["keyword"]))
	}
	kind, op, _ := strings.Cut(path, " ")
	if kind == "backup" || kind == "snapshot" {
		base := "/recovery-points/" + kind
		point := base + "/" + o["id"]
		switch op {
		case "list":
			return get(base)
		case "get":
			data, e := get(base)
			if e != nil {
				return nil, e
			}
			rows, _ := data.([]any)
			for _, item := range rows {
				m, _ := item.(object)
				if fmt.Sprint(m["id"]) == o["id"] {
					return m, nil
				}
			}
			return nil, errors.New("未找到恢复点")
		case "create":
			return a.call("POST", base, nil)
		case "restore":
			return a.call("POST", point+"/restore", nil)
		case "delete":
			return a.call("DELETE", point, nil)
		case "update":
			return a.call("PUT", point, object{"label": o["label"]})
		}
	}
	return a.network(kind, op, o)
}
func run(args []string, w io.Writer) error {
	var file string
	compact := false
	var rest []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			compact = true
		case "--config":
			i++
			if i >= len(args) || args[i] == "" {
				return errors.New("--config 需要文件路径")
			}
			file = args[i]
		default:
			rest = append(rest, args[i])
		}
	}
	c, params, help, e := resolve(rest)
	if e != nil {
		return e
	}
	if help {
		showHelp(w, c)
		return nil
	}
	o, e := parse(c, params)
	if e != nil {
		return e
	}
	cfg, e := readConfig(file)
	if e != nil {
		return e
	}
	a := newClient(cfg)
	info, e := a.connect(c.path)
	if e != nil {
		return e
	}
	result, e := a.execute(c.path, o, info)
	if e != nil {
		return e
	}
	if result == nil {
		return nil
	}
	enc := json.NewEncoder(w)
	if !compact {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(result); err != nil {
		return err
	}
	m, _ := result.(object)
	if m["state"] == "failed" || m["state"] == "unknown" {
		return errors.New("请核对返回状态和任务回执")
	}
	return nil
}
func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "oqc:", err)
		os.Exit(1)
	}
}
