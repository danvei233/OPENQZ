package domain

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// LocalizeStatus is only for controller status documents. IDs, status codes,
// command output and arbitrary settings are not display diagnostics.
func LocalizeStatus(v any) {
	switch data := v.(type) {
	case []any:
		for _, row := range data {
			LocalizeStatus(row)
		}
	case map[string]any:
		for key, value := range data {
			if text, ok := value.(string); ok && (key == "error" || key == "lastError") {
				data[key] = Message(text)
			} else {
				LocalizeStatus(value)
			}
		}
	}
}

// Old tasks, system tools and remote controllers can still send plain text.
// Only use this adapter on diagnostics, never on command output or user data.
var (
	capacityText    = regexp.MustCompile(`(?i)insufficient (cpu|memory|instances) capacity: allocated=(\d+) requested=(\d+) limit=(\d+)`)
	storageText     = regexp.MustCompile(`no storage location has (\d+) bytes available in pool (\d+)`)
	portText        = regexp.MustCompile(`iKuai rule ([0-9]+) already owns that label or external port/protocol`)
	loginText       = regexp.MustCompile(`iKuai login Result (-?\d+)`)
	nodeHTTPText    = regexp.MustCompile(`^节点 HTTP (\d{3})(.*)$`)
	boundText       = regexp.MustCompile(`^(minimum|maximum)( length)? is (-?\d+(?:\.\d+)?)$`)
	englishSentence = regexp.MustCompile(`(?i)[a-z]{3,} (?:[a-z]{2,} ){1,}[a-z]{2,}`)
)

func legacyDetail(text string) string {
	if m := nodeHTTPText.FindStringSubmatch(text); m != nil {
		code, _ := strconv.Atoi(m[1])
		message := NodeHTTP(code).Error()
		tail := strings.TrimLeft(m[2], "：: ")
		if strings.ContainsFunc(tail, func(r rune) bool { return unicode.Is(unicode.Han, r) }) && !englishSentence.MatchString(tail) {
			message += "：" + tail
		}
		return message
	}
	if action, ok := strings.CutPrefix(text, "新控制器尚未提供此用户台操作: "); ok {
		return UnsupportedOperation(action).Error()
	}
	if m := capacityText.FindStringSubmatch(text); m != nil {
		a, e1 := strconv.ParseUint(m[2], 10, 64)
		r, e2 := strconv.ParseUint(m[3], 10, 64)
		l, e3 := strconv.ParseUint(m[4], 10, 64)
		if e1 == nil && e2 == nil && e3 == nil {
			return InsufficientCapacity(strings.ToLower(m[1]), a, r, l).Error()
		}
	}
	if m := storageText.FindStringSubmatch(text); m != nil {
		size, e1 := strconv.ParseUint(m[1], 10, 64)
		pool, e2 := strconv.ParseUint(m[2], 10, 64)
		if e1 == nil && e2 == nil {
			return StorageShortage(pool, size).Error()
		}
	}
	if m := portText.FindStringSubmatch(text); m != nil {
		return PortOccupied(m[1]).Error()
	}
	if m := loginText.FindStringSubmatch(text); m != nil {
		if code, err := strconv.Atoi(m[1]); err == nil {
			return RouterLogin(code).Error()
		}
	}
	if m := boundText.FindStringSubmatch(text); m != nil {
		label := "数值"
		if m[2] != "" {
			label = "长度"
		}
		if m[1] == "minimum" {
			return label + "至少为 " + m[3]
		}
		return label + "最多为 " + m[3]
	}
	lower := strings.ToLower(text)
	for _, rule := range diagnostics {
		if strings.Contains(lower, rule.match) {
			return rule.message
		}
	}
	return ""
}

// Message produces a display string without rewriting stored task evidence.
func Message(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	for _, prefix := range []string{ErrInvalid.Error(), ErrConflict.Error(), "invalid request", "record or task conflicts with current state"} {
		if tail, ok := strings.CutPrefix(text, prefix); ok && (strings.HasPrefix(strings.TrimSpace(tail), ":") || strings.HasPrefix(tail, "：")) {
			text = strings.TrimLeft(tail, " :：")
			break
		}
	}
	if !strings.ContainsAny(text, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		return text
	}
	for _, prefix := range []string{"节点操作未完成（", "节点拒绝了网络规则请求（"} {
		if tail, ok := strings.CutPrefix(text, prefix); ok && strings.HasSuffix(tail, "）") {
			text = strings.TrimSpace(strings.TrimSuffix(tail, "）"))
			break
		}
	}
	if prefix, tail, ok := strings.Cut(text, "："); ok && (strings.HasSuffix(prefix, "失败") || strings.HasPrefix(prefix, "任务 ") || strings.Contains(prefix, "已扩容") || strings.Contains(prefix, "已创建")) {
		if detail := legacyDetail(tail); detail != "" {
			return prefix + "：" + detail
		}
		if !strings.ContainsFunc(tail, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			return prefix + "：" + ErrUnknown.Error()
		}
	}
	if detail := legacyDetail(text); detail != "" {
		return detail
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Han, r) }) && !englishSentence.MatchString(text) {
		return text
	}
	return ErrUnknown.Error()
}

// The first matching cause wins. Keep specific native errors ahead of transport errors.
var diagnostics = []struct{ match, message string }{
	{"invalid credentials or session", ErrUnauthorized.Error()},
	{"invalid request", ErrInvalid.Error()},
	{"record not found", ErrNotFound.Error()},
	{"record missing", ErrHostMissing.Error()},
	{"record or task conflicts with current state", ErrConflict.Error()},
	{"request key already has a different operation", ErrRequestConflict.Error()},
	{"instance already has a mutation running", ErrBusy.Error()},
	{"task execution is already running", ErrTaskRunning.Error()},
	{"task id already has a different request", ErrTaskConflict.Error()},
	{"configured host vcpu quota", "宿主机 CPU 配额不足，请减少申请的核数或提高上限"},
	{"configured host memory quota", "宿主机内存配额不足，请减少申请的内存或提高上限"},
	{"invalid vcpu count", ErrVCPU.Error()},
	{"startup memory must", ErrStartupMemory.Error()},
	{"no storage location", "存储池剩余空间不足，请检查磁盘配额"},
	{"disk size exceeds 64 tib", ErrDiskSize.Error()},
	{"insufficient storage capacity", ErrStorageGrowth.Error()},
	{"no space left on device", ErrStorageGrowth.Error()},
	{"not enough space on the disk", ErrStorageGrowth.Error()},
	{"storage pool location is unavailable", ErrStorageLocation.Error()},
	{"storage location is not a directory", "存储路径须指向文件夹，请检查存储池设置"},
	{"storage locations must be unique", ErrStorageDirectory.Error()},
	{"storage pools require unique", ErrStorageConfig.Error()},
	{"vhd shrinking", "虚拟磁盘仅支持扩容，请填写大于当前容量的数值"},
	{"without a checkpoint chain", "磁盘仍有快照链，请先处理快照再扩容"},
	{"smaller than the installation image", "系统盘小于所选镜像，请增大系统盘容量或更换镜像"},
	{"expected a linear root lv", "根卷的存储布局不支持自动扩展，请联系技术人员检查分区"},
	{"expected one root pv", "系统卷组包含多个物理卷，请联系技术人员检查分区"},
	{"another partition follows", "系统分区后方有其他分区，缺少连续空间，请检查磁盘布局"},
	{"no adjacent free space", "系统卷后方缺少连续空间，请检查恢复分区的位置"},
	{"expected a healthy ntfs", "请确认 Windows 系统盘为健康的 NTFS 卷"},
	{"requires growpart", "扩展系统分区需要在云主机内安装 growpart 工具"},
	{"unsupported system filesystem", "当前系统盘的文件系统暂不支持自动扩展"},
	{"partition verification failed", "分区容量校验失败，请核对实际大小后再操作"},
	{"filesystem verification failed", "文件系统容量校验失败，请核对实际大小"},
	{"windows volume size verification failed", "系统卷容量校验失败，请核对实际大小"},
	{"checkpoint label already exists", "快照名称已存在，请更换名称"},
	{"checkpoint still exists", "快照仍然存在，请刷新快照列表后核对"},
	{"without checkpoints", ErrBackupChain.Error()},
	{"verified cold backup requires the vm powered off", ErrColdBackup.Error()},
	{"backup checksum mismatch", "备份校验失败，请改用其他完整备份"},
	{"backup manifest identity mismatch", ErrBackupManifest.Error()},
	{"backup directory", "备份目录异常，请检查存储池路径和访问权限"},
	{"guest-injected system template", ErrTemplate.Error()},
	{"installation media is unavailable", ErrMediaUnavailable.Error()},
	{"media reference unavailable", ErrMediaUnavailable.Error()},
	{"invalid media ownership", "镜像归属无效，请重新选择所属系统或线路"},
	{"vm must be off", "请先关闭云主机，待关机完成后再操作"},
	{"vm powered off", "请先关闭云主机，待关机完成后再操作"},
	{"requires a running vm", ErrGuestRunning.Error()},
	{"did not shut down", "关机超时，请检查云主机当前状态"},
	{"guestagent shutdown was not observed", ErrGuestShutdown.Error()},
	{"no active enrollment", "该云主机尚未绑定到当前宿主机，请检查控制器绑定"},
	{"guest is offline", ErrGuestOffline.Error()},
	{"guest capability unavailable", ErrGuestUnsupported.Error()},
	{"guest control session changed", ErrGuestChanged.Error()},
	{"guest terminal unavailable", ErrGuestTerminal.Error()},
	{"terminal session unavailable", ErrTerminalSession.Error()},
	{"terminal session limit reached", ErrTerminalLimit.Error()},
	{"guest rejected password", "云主机拒绝了新密码，请检查系统密码复杂度要求"},
	{"local account identity mismatch", "系统账号与当前云主机不匹配，请核对登录账号"},
	{"guestagent process", "来宾代理执行失败，请检查云主机内的系统服务和操作权限"},
	{"guestservice binding", ErrGuestBindingMismatch.Error()},
	{"forwarding ranges must contain", ErrForwardRangeCount.Error()},
	{"forwarding ranges must both", ErrForwardRangePair.Error()},
	{"ikuai is not configured", ErrRouterMissing.Error()},
	{"registered ikuai mapping was not found", ErrRouterRuleMissing.Error()},
	{"ikuai rule changed", ErrRouterRuleChanged.Error()},
	{"mapping target must match", ErrMappingTarget.Error()},
	{"mapping external port is outside", ErrMappingRange.Error()},
	{"vsock policy permits", ErrRescueOnly.Error()},
	{"restore normal forwarding before", ErrFailoverActive.Error()},
	{"nat address is reserved", ErrNATReserved.Error()},
	{"outside the enrolled pool", ErrNATPool.Error()},
	{"firewall priority is already used", "该方向已有相同优先级的防火墙规则，请更换优先级"},
	{"configured virtual switch is missing", "找不到已配置的虚拟交换机，请检查宿主机网络设置"},
	{"address already in use", "该端口已被占用，请选择其他端口"},
	{"already in use", "端口或资源已被占用，请检查后重试"},
	{"connection refused", "目标服务拒绝连接，请检查服务状态、地址和端口"},
	{"connection reset", "连接已中断，请刷新后确认操作结果"},
	{"no such host", "无法解析主机地址，请检查域名和 DNS 设置"},
	{"certificate has expired", "连接证书已过期，请联系管理员更新证书"},
	{"certificate signed by unknown", "连接证书未通过信任验证，请联系管理员检查证书"},
	{"context deadline exceeded", ErrHostTimeout.Error()},
	{"timed out", ErrHostTimeout.Error()},
	{"timeout", ErrHostTimeout.Error()},
	{"context canceled", "请求已中断，请刷新后查看操作结果"},
	{"guest operation access denied", ErrGuestAccess.Error()},
	{"permission denied", ErrForbidden.Error()},
	{"access is denied", "系统拒绝访问，请联系管理员检查服务账号权限"},
	{"readback differs", "操作后的实际配置与目标值不一致，请刷新后核对"},
	{"plugin page result exceeds", "插件返回的内容过大，请减少查询范围后重试"},
	{"value is required", "请填写此项"},
	{"select a declared option", "请从列表中选择有效选项"},
	{"expected a safe integer", "请输入有效的整数"},
	{"expected a number", "请输入数字"},
	{"expected true or false", "请选择开启或关闭"},
	{"expected text", "请输入文本"},
	{"value does not match", "输入格式有误，请按要求填写"},
}
