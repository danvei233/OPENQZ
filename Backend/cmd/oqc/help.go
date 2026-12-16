package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

type command struct{ path, desc, usage, example string }

var commands = buildCommands()

func buildCommands() []command {
	cs := []command{
		{"", "OpenQZ · 实例控制台", "<命令> [参数] [--json] [--config 路径]", "info --json"},
		{"login", "使用实例面板账号登录并刷新本地会话", "", "login --config config.toml"},
		{"logout", "注销当前面板会话并清除本机缓存", "", ""},
		{"info", "查看实例配置、网络与配额快照", "", ""},
		{"getstatus", "向节点刷新实例状态", "", ""},
		{"tasks", "查询操作回执，按任务 ID 核对执行结果", "", ""},
		{"monitor", "读取 CPU、内存和流量监控", "", ""},
		{"start", "开机", "", ""}, {"stop", "正常关机", "", ""}, {"restart", "重启系统", "", ""}, {"poweroff", "强制断电，未保存的数据可能丢失", "--yes", ""},
		{"password", "修改系统密码（8–128 字符），交互输入或设置 OQC_NEW_PASSWORD", "", ""},
		{"shell", "连接 Guest 交互终端（vsock / Hyper-V Socket），Ctrl+] 退出，Ctrl+C 发送至远端", "", ""},
		{"guest", "Guest 服务与网络灾备", "<子命令>", "guest status"},
		{"guest status", "查看 Guest 在线状态、版本和能力", "", ""},
		{"guest get", "查看灾备策略和探测状态", "", ""},
		{"guest set", "保存灾备策略；manual 模式可指定 active", "--mode auto|manual|disabled --ports all|remote [--probe 地址] [--active true|false]", "guest set --mode auto --ports remote"},
		{"guest reset", "关闭灾备并重置为仅远程端口", "", ""},
		{"guest grow-root", "扩展系统分区至可用空间上限", "--yes", ""},
		{"port available", "查询 5 个可用公网端口", "[--keyword 数字]", "port available --keyword 30"},
	}
	for _, r := range []struct{ key, title, flags, example string }{
		{"port", "端口映射", "--source 公网端口 --target 内网端口 [--name 名称]", "--source 30022 --target 22 --name SSH"},
		{"web", "Web 域名白名单", "--domain 域名", "--domain www.example.com"},
		{"firewall", "防火墙规则", "--direction in|out --method accept|drop --protocol TCP|UDP|ICMP|ANY [--port 端口或ANY] [--ip IP或CIDR或ANY] [--priority 1-65535]", "--direction in --method accept --protocol TCP --port 443 --ip 192.0.2.1"},
		{"snapshot", "快照", "", ""}, {"backup", "备份", "", ""},
	} {
		k, t := r.key, r.title
		cs = append(cs, command{k, t, "<子命令>", k + " list"}, command{k + " list", "列出" + t + "及其 ID", "", ""}, command{k + " get", "按 ID 查看" + t, "<ID>", k + " get 123"}, command{k + " create", "创建" + t, r.flags, strings.TrimSpace(k + " create " + r.example)}, command{k + " delete", "删除指定" + t, "<ID> --yes", k + " delete 123 --yes"})
		if r.flags == "" {
			cs = append(cs, command{k + " update", "修改显示名称，保留底层恢复点标识", "<ID> --label 名称", k + " update 123 --label 升级前"}, command{k + " restore", "恢复" + t + "，会覆盖当前数据", "<ID> --yes", k + " restore 123 --yes"})
		} else {
			cs = append(cs, command{k + " update", "替换规则；只传要修改的字段。替换可能短暂中断，ID 会变化", "<ID> [" + r.flags + "]", k + " update 123 " + r.example})
		}
	}
	return cs
}
func lookup(path string) (command, bool) {
	for _, c := range commands {
		if c.path == path {
			return c, true
		}
	}
	return command{}, false
}
func showHelp(w io.Writer, c command) {
	fmt.Fprintf(w, "%s\n用法：%s\n", c.desc, strings.TrimSpace("oqc "+strings.TrimSpace(c.path+" "+c.usage)))
	if c.path == "" {
		fmt.Fprintln(w, "使用实例面板账号：OQC_API、OQC_ACCOUNT、OQC_PASSWORD。首次执行自动登录。\n--json 输出紧凑 JSON；--config 指定 TOML 文件。\n\n命令：")
	}
	for _, sub := range commands {
		key, last, _ := strings.Cut(sub.path, " ")
		if c.path == "" && last == "" && key != "" {
			fmt.Fprintf(w, "  %-12s %s\n", key, sub.desc)
		} else if key == c.path && last != "" {
			fmt.Fprintf(w, "  %-12s %s\n", last, sub.desc)
		}
	}
	switch c.path {
	case "login":
		fmt.Fprintln(w, `配置文件：Linux ~/.config/oqc/config.toml，Windows %AppData%\oqc\config.toml；可用 --config 或 OQC_CONFIG 指定。环境变量优先。
api = "https://panel.example.com/api/v1/portal"
account = "实例名"
password = "面板密码"
会话保存在用户缓存目录。更换凭据后执行 oqc login。`)
	case "firewall create", "firewall update":
		fmt.Fprintln(w, "创建默认：端口 ANY、IP ANY、优先级 1000。ICMP 和 ANY 协议使用端口 ANY。")
	case "port create", "port update":
		fmt.Fprintln(w, "端口范围 1–65535；使用 oqc port available 查询节点可用端口。")
	case "start", "stop", "restart", "poweroff", "snapshot restore", "backup restore", "backup create", "snapshot create":
		fmt.Fprintln(w, "pending 表示节点处理中，可用 oqc tasks 查询。")
	}
	if c.example != "" {
		fmt.Fprintln(w, "示例：oqc "+c.example)
	}
	if c.path == "" {
		fmt.Fprintln(w, "逐级查看：oqc port --help → oqc port create --help")
	} else if c.usage == "<子命令>" {
		fmt.Fprintln(w, "更多：oqc "+c.path+" <子命令> --help")
	}
}
func resolve(args []string) (command, []string, bool, error) {
	help := len(args) == 0 || slices.Contains(args, "--help") || slices.Contains(args, "-h")
	if len(args) > 0 && args[0] == "help" {
		args = args[1:]
		help = true
	}
	c := commands[0]
	for len(args) > 0 && !strings.HasPrefix(args[0], "-") && (c.path == "" || c.usage == "<子命令>") {
		path := strings.TrimSpace(c.path + " " + args[0])
		next, ok := lookup(path)
		if !ok {
			return c, nil, false, fmt.Errorf("未知命令 %s，请查看 oqc %s --help", path, c.path)
		}
		c = next
		args = args[1:]
	}
	return c, args, help || ((c.path == "" || c.usage == "<子命令>") && len(args) == 0), nil
}
