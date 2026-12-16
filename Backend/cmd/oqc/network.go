package main

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"regexp"
	"strconv"
	"strings"
)

const rulesPath = "/network/rules"

var fields = map[string]string{"source": "sourcePort", "target": "destinationPort", "name": "name", "domain": "domain", "direction": "direction", "method": "method", "protocol": "protocol", "port": "port", "ip": "ip", "priority": "priority"}
var validDomain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`).MatchString

func definition(kind string, old object, o options) (object, error) {
	d := object{"kind": kind}
	if kind == "firewall" {
		d["port"] = "ANY"
		d["ip"] = "ANY"
		d["priority"] = "1000"
	}
	for flag, key := range fields {
		if v, ok := old[key]; ok {
			d[key] = v
		}
		if v, ok := o[flag]; ok {
			d[key] = v
		}
	}
	if kind == "port" {
		for _, k := range []string{"sourcePort", "destinationPort"} {
			n, e := strconv.ParseUint(fmt.Sprint(d[k]), 10, 16)
			if e != nil || n == 0 {
				return nil, errors.New("端口范围为 1–65535")
			}
		}
	}
	if kind == "domain" {
		s := strings.TrimSuffix(strings.ToLower(fmt.Sprint(d["domain"])), ".")
		if !validDomain(s) || len(s) > 253 || net.ParseIP(s) != nil {
			return nil, errors.New("请填写有效域名")
		}
		d["domain"] = s
	}
	return d, nil
}
func (a *client) network(kind, op string, o options) (any, error) {
	if kind == "web" {
		kind = "domain"
	}
	if op == "create" {
		body, e := definition(kind, nil, o)
		if e != nil {
			return nil, e
		}
		return a.call("POST", rulesPath, body)
	}
	v, e := a.call("GET", rulesPath, nil)
	if e != nil {
		return nil, e
	}
	data, ok := v.(object)
	if !ok {
		return nil, errors.New("网络规则响应格式异常")
	}
	rows, _ := data["rules"].([]any)
	filtered := []object{}
	var selected, old object
	for _, r := range rows {
		row, _ := r.(object)
		rule, _ := row["rule"].(object)
		if rule["kind"] != kind {
			continue
		}
		filtered = append(filtered, row)
		if fmt.Sprint(row["id"]) == o["id"] {
			selected, old = row, rule
		}
	}
	if op == "list" {
		data["rules"] = filtered
		return data, nil
	}
	if selected == nil {
		return nil, errors.New("未找到指定类型的规则")
	}
	if op == "get" {
		return selected, nil
	}
	if old["legacySystem"] == true || data["busy"] == true {
		return nil, errors.New("系统规则或网络任务执行中，当前仅可查看")
	}
	del := func() (any, error) { return a.call("DELETE", rulesPath+"/"+o["id"], nil) }
	if op == "delete" {
		return del()
	}
	if op != "update" || selected["state"] != "ready" {
		return nil, errors.New("仅可修改已生效的规则")
	}
	next, e := definition(kind, old, o)
	if e != nil {
		return nil, e
	}
	prev, e := definition(kind, old, nil)
	if e != nil {
		return nil, e
	}
	if maps.Equal(prev, next) {
		return selected, nil
	}
	add := func(rule object) (any, error) { return a.call("POST", rulesPath, rule) }
	limit, _ := strconv.Atoi(fmt.Sprint(data[kind+"Limit"]))
	if kind == "firewall" || limit > len(filtered) && (kind == "domain" || next["sourcePort"] != prev["sourcePort"]) {
		created, err := add(next)
		if err = taskResult(created, err); err != nil {
			return nil, err
		}
		if err = taskResult(del()); err != nil {
			return nil, fmt.Errorf("新规则已生效，删除原规则：%w", err)
		}
		return created, nil
	}
	if err := taskResult(del()); err != nil {
		return nil, err
	}
	created, err := add(next)
	err = taskResult(created, err)
	if err == nil {
		return created, nil
	}
	var api *apiError
	if errors.Is(err, errRejected) || errors.As(err, &api) && (api.status == 400 || api.status == 403 || api.status == 404 || api.status == 409 || api.status == 422) {
		if rollback := taskResult(add(prev)); rollback != nil {
			return nil, fmt.Errorf("替换失败：%v；恢复原规则：%w", err, rollback)
		}
		return nil, fmt.Errorf("已恢复原规则：%w", err)
	}
	return nil, fmt.Errorf("原规则已删除，新规则待核实：%w", err)
}

var errRejected = errors.New("节点拒绝")

func taskResult(v any, err error) error {
	if err != nil {
		return err
	}
	m, _ := v.(object)
	switch m["state"] {
	case "succeeded":
		return nil
	case "failed":
		return fmt.Errorf("%w：%v", errRejected, m["message"])
	}
	return fmt.Errorf("任务 %v 状态 %v，请使用 oqc tasks 核对", m["id"], m["state"])
}
