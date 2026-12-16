package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestCapacityFeedback(t *testing.T) {
	cpu := InsufficientCapacity("cpu", 175, 4, 177).Error()
	for _, part := range []string{"上限 177 核", "已分配 175 核", "本次申请 4 核", "还差 2 核"} {
		if !strings.Contains(cpu, part) {
			t.Fatal(cpu)
		}
	}
	if got := Message("节点操作未完成（insufficient cpu capacity: allocated=175 requested=4 limit=177）"); got != cpu {
		t.Fatal(got)
	}
	if got := InsufficientCapacity("memory", 2<<30, 512<<20, 2<<30).Error(); !strings.Contains(got, "还差 512 MiB") {
		t.Fatal(got)
	}
	if got := InsufficientCapacity("instances", 12, 1, 10).Error(); !strings.Contains(got, "还差 3 台") {
		t.Fatal(got)
	}
	if got := InsufficientCapacity("memory", 437760<<20, 24<<30, 436736<<20).Error(); !strings.Contains(got, "上限 426.5 GiB，已分配 427.5 GiB，本次申请 24 GiB，还差 25 GiB") || !strings.Contains(got, "关机") {
		t.Fatal(got)
	}
}

func TestDisplayDiagnostics(t *testing.T) {
	for raw, want := range map[string]string{
		"节点操作未完成（节点 HTTP 401）":                                                                       "节点身份验证失败",
		"节点拒绝了网络规则请求（节点 HTTP 404）":                                                                   "状态码 404",
		"节点操作未完成（新控制器尚未提供此用户台操作: recreate）":                                                          "重建",
		"磁盘已扩容，CPU 或内存修改未完成，请核对宿主机资源：insufficient cpu capacity: allocated=175 requested=4 limit=177": "磁盘已扩容",
		"节点拒绝了网络规则请求（iKuai rule 42 already owns that label or external port/protocol）":               "爱快规则 42",
		"节点操作未完成（GuestAgent process exited (): Expected a linear root LV ）":                          "根卷",
		"节点操作未完成（unexpected fault）":                                                                  ErrUnknown.Error(),
		"任务 42（开通，处理中）尚未结束：context deadline exceeded":                                                "任务 42",
		"insufficient memory capacity: allocated=1 requested=512 limit=18446744073709551616":         ErrUnknown.Error(),
		"设置系统密码失败：guest is offline":                                                                  "设置系统密码失败：来宾服务离线",
	} {
		if got := Message(raw); !strings.Contains(got, want) || Message(got) != got {
			t.Errorf("%s => %s", raw, got)
		}
	}
	err := InvalidNumber("memoryGB", 1, 64, true)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(Message(err.Error()), "内存（GB）须填写 1 至 64 之间的整数") {
		t.Fatal(err)
	}
}

func TestStatusLeavesProtocolAndOutputAlone(t *testing.T) {
	const id = int64(9007199254740993)
	const raw = "context deadline exceeded"
	row := map[string]any{"id": id, "state": "failed", "output": raw, "name": raw, "lastError": raw}
	LocalizeStatus([]any{row})
	if row["lastError"] != ErrHostTimeout.Error() || row["output"] != raw || row["name"] != raw || row["state"] != "failed" || row["id"] != id {
		t.Fatal(row)
	}
}
