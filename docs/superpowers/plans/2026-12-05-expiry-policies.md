# 到期停用与续期恢复实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 OpenQZ 实例加入到期策略、KVM/Hyper-V 自动停用与宽限期续期恢复，并在管理台和用户台展示到期状态。

**Architecture:** `master` 层维护策略解析和过期状态机，GORM store 持久化策略、到期时间和恢复快照，QZ client 执行同步关机/联网操作。Gin 暴露管理员配置接口，Vue 管理台维护规则和日期，MMUI 适配器显示实例到期时间。

**Tech Stack:** Go、Gin、validator、GORM、SQLite/MySQL/Postgres、Vue 3、Vite、MMUI、Ant Design Vue。

**Spec:** `docs/superpowers/specs/2026-12-05-expiry-policies-design.md`

## Global Constraints

- 保持旧主控数据库、用户和虚拟机不变。
- 到期策略只作用于 OpenQZ 新数据库中登记的实例。
- 到期动作限于正常关机与断网；实例保持留存。
- 宽限期内续期恢复停用前的电源和网络状态。
- 节点类型使用 `kvm` 与 `hyperv`；KVM 路由使用 `/api/v1/vhost`。
- 默认策略关闭、默认动作 `shutdown`、默认宽限期 72 小时，宽限期上限 8760 小时。

## Review Focus

- 正在运行的实例到期后按节点规则执行动作，并准确保存此前状态。
- 原本已关机或已断网的实例到期后，恢复时保留原来的停用状态。
- 宽限期内续期触发恢复；宽限期后续期保留停用状态。
- 节点操作失败后实例不显示已成功停用，并能在下一调度周期重试。
- 禁用全局策略、禁用节点覆盖规则、空到期时间和重复规则保持可预测行为。

---

### Task 1: 修正 QZ 节点类型名称

**Files:**
- Modify: `Backend/internal/master/service.go`
- Modify: `Backend/internal/httpapi/server.go`
- Modify: `Backend/internal/qz/client.go`
- Modify: `Backend/internal/qz/client_test.go`
- Modify: `Backend/internal/master/flow_test.go`
- Modify: `Frontend/admin/src/lib/display.js`
- Modify: `Frontend/admin/src/pages/NodesPage.vue`

**Interfaces:**
- Node JSON type values become `kvm` and `hyperv`.
- `kvm` keeps the existing `/api/v1/vhost` QZ request implementation.

- [ ] **Step 1: Add failing KVM node validation and protocol assertions**

Cover KVM node creation, async envelope, sync power commands, and rejection of `pve`.

- [ ] **Step 2: Run focused Go tests and confirm the old label fails**

Run: `go test ./internal/master ./internal/qz ./internal/httpapi`

- [ ] **Step 3: Rename the node discriminator and admin UI label**

Keep the KVM request payload and URL unchanged.

- [ ] **Step 4: Run focused Go and admin tests**

Run: `go test ./internal/master ./internal/qz ./internal/httpapi`

Run: `npm test`

---

### Task 2: Add policy and expiration domain behavior

**Files:**
- Modify: `Backend/internal/master/types.go`
- Modify: `Backend/internal/master/service.go`
- Create: `Backend/internal/master/expiry_test.go`
- Modify: `Backend/internal/master/flow_test.go`

**Interfaces:**
- Add `ExpirySettings`, `ExpiryRule`, and an internal expiry snapshot.
- Add service methods to read/save settings, update an instance expiry, and process due instances.
- The repository exposes persisted settings, all admin-visible instances, expiry update, snapshot save/clear, and state updates.

- [ ] **Step 1: Write failing tests for defaults, validation, node override, and grace recovery**

Assert immediate shutdown/disconnect on expiry, restoration during the grace window, retention after the grace window, no action when disabled, and preservation of a previously stopped/disconnected state.

- [ ] **Step 2: Run `go test ./internal/master` and confirm the missing behavior**

- [ ] **Step 3: Implement the policy resolver and expiry state machine**

Treat node rules as full overrides. Skip instances with a busy task. Retry failed node actions on the next run.

- [ ] **Step 4: Run `go test ./internal/master`**

---

### Task 3: Persist expiry data and run the scheduler

**Files:**
- Modify: `Backend/internal/store/gorm.go`
- Modify: `Backend/cmd/openqz/main.go`
- Create or modify: `Backend/internal/store/expiry_test.go`

**Interfaces:**
- GORM migrates the `expires_at`, network-disabled and recovery-snapshot instance columns.
- Settings persist as one JSON document under an OpenQZ-only settings row.
- Runtime invokes the expiry processor once at startup and once per minute.

- [ ] **Step 1: Add failing store tests for policy round-trip and instance snapshot persistence**

- [ ] **Step 2: Run `go test ./internal/store` and confirm the missing persistence**

- [ ] **Step 3: Implement idempotent GORM migrations and repository methods**

- [ ] **Step 4: Add the minute scheduler and ensure shutdown cancels it**

- [ ] **Step 5: Run `go test ./...`**

---

### Task 4: Add QZ network controls and verify both protocols

**Files:**
- Modify: `Backend/internal/qz/client.go`
- Modify: `Backend/internal/qz/client_test.go`

**Interfaces:**
- `Operation.Action` uses `disconnect` and `connect` for network controls.
- KVM uses `/api/v1/vhost/closeNetwork` and `/api/v1/vhost/openNetwork` with `host_name`.
- Hyper-V uses `/api/qzcloud/SetVmNicsStateHyperV` with `vm_name`, state `2` to disconnect and state `1` to reconnect.

- [ ] **Step 1: Add failing protocol tests for both actions on both node types**

- [ ] **Step 2: Run `go test ./internal/qz` and confirm failures**

- [ ] **Step 3: Implement QZ request selection and response validation**

- [ ] **Step 4: Run `go test ./internal/qz`**

---

### Task 5: Expose settings and expiry APIs

**Files:**
- Modify: `Backend/internal/httpapi/server.go`
- Modify: `Backend/internal/httpapi/server_test.go`
- Modify: `Frontend/admin/src/lib/api.js`

**Interfaces:**
- `GET /api/v1/admin/settings/expiry`
- `PUT /api/v1/admin/settings/expiry`
- `PUT /api/v1/admin/instances/:id/expiry` with `expiresAt` as RFC3339 or null
- Settings and expiry updates require an administrator session.

- [ ] **Step 1: Add failing API tests for authorized access, validation, and unauthorized access**

- [ ] **Step 2: Run `go test ./internal/httpapi` and confirm failures**

- [ ] **Step 3: Add Gin bindings and service calls**

- [ ] **Step 4: Add typed frontend API methods**

- [ ] **Step 5: Run `go test ./internal/httpapi` and admin API tests**

---

### Task 6: Add admin policy and instance expiry controls

**Files:**
- Create: `Frontend/admin/src/pages/ExpirySettingsPage.vue`
- Modify: `Frontend/admin/src/App.vue`
- Modify: `Frontend/admin/src/workbench.mjs`
- Modify: `Frontend/admin/src/lib/api.js`
- Modify: `Frontend/admin/src/pages/InstancePage.vue`
- Modify: `Frontend/admin/src/style.css`
- Modify: `Frontend/admin/tests/api.test.mjs`

**Interfaces:**
- A settings workbench tab edits the global policy and node-specific rules.
- Instance details show the expiry timestamp and allow setting, extending, or clearing it.

- [ ] **Step 1: Add failing tests for settings tab identity and API payloads**

- [ ] **Step 2: Implement settings page, rule editor, and expiry date control**

- [ ] **Step 3: Run `npm test` and `npm run build`**

---

### Task 7: Display expiry status in MMUI and verify the whole project

**Files:**
- Modify: `Frontend/portal/src/mmui/api/adapters/openqzAdapter.js`
- Modify: `Frontend/portal/tests/openqz-adapter.test.mjs`
- Modify: `docs/FEATURE_INVENTORY.md`

- [ ] **Step 1: Add an adapter test asserting the expiry timestamp mapping**

- [ ] **Step 2: Map `expiresAt` into the native MMUI expiry field**

- [ ] **Step 3: Run portal tests/build and `npm audit --omit=dev`**

- [ ] **Step 4: Run `go test ./...`, `go vet ./...`, admin tests/build, and update feature status**
