import { defineStore } from 'pinia';
import { inject } from 'vue';
import { mmuiApi as defaultApi } from '@/api';

export const dashboardScope = Symbol('mmui dashboard');
let nextDashboardId = 0;

function buildPortQuotaLabel(used, total) {
  return `创建端口数：${used}/${total}`;
}

function buildPortQuickSubtitle(used, total) {
  return `数目：${used}/${total}`;
}

function buildSnapshotQuotaLabel(used, total) {
  return `创建快照数：${used}/${total}`;
}

function buildBackupQuotaLabel(used, total) {
  return `创建备份数：${used}/${total}`;
}

function buildQuickSubtitle(used, total) {
  return `数目：${used}/${total}`;
}

function buildCountSubtitle(count) {
  return `数目：${count}`;
}

function defineDashboardStore(id, mmuiApi) {
  let monitorRequest;
  return defineStore(id, {
  state: () => ({
    ready: false,
    loading: false,
    payload: null,
    monitorError: '',
    monitorSampleMissing: false,
  }),
  getters: {
    hasNetworkRuleApi: () => typeof mmuiApi.dashboard.getNetworkRuleMeta === 'function',
    hasThumbnailApi: () => typeof mmuiApi.dashboard.getThumbnail === 'function',
    hasMonitorHistoryApi: () => typeof mmuiApi.dashboard.getMonitorHistory === 'function',
    hasCredentialsApi: () => typeof mmuiApi.dashboard.getCredentials === 'function',
    hasGuestStatusApi: () => typeof mmuiApi.dashboard.getGuestStatus === 'function',
    hasGuestFailoverApi: () => typeof mmuiApi.dashboard.getGuestFailover === 'function',
    host: (state) => state.payload?.host ?? {},
    quotas: (state) => state.payload?.quotas ?? {},
    monitors: (state) => state.payload?.monitors ?? {},
    brand: (state) => state.payload?.brand ?? {},
    quickLinks: (state) => state.payload?.quickLinks ?? [],
    portableActions: (state) => state.payload?.portableActions ?? [],
    pages: (state) => state.payload?.pages ?? {},
  },
  actions: {
    connectGuestTerminal(){return mmuiApi.dashboard.connectGuestTerminal()},
    async getGuestStatus() {
      return mmuiApi.dashboard.getGuestStatus();
    },
    growGuestRoot() {
      return mmuiApi.dashboard.growGuestRoot();
    },
    async getGuestFailover() {
      return mmuiApi.dashboard.getGuestFailover();
    },
    async setGuestFailover(policy) {
      return mmuiApi.dashboard.setGuestFailover(policy);
    },
    syncQuickLinkSubtitle(targetKey, subtitle) {
      if (!Array.isArray(this.payload?.quickLinks)) {
        return;
      }

      this.payload.quickLinks = this.payload.quickLinks.map((item) => (
        item.key === targetKey ? { ...item, subtitle } : item
      ));
    },
    syncPortMappings(rows, options = {}) {
      if (!this.payload?.pages?.port) {
        return rows;
      }

      const meta = mmuiApi.dashboard.getNetworkRuleMeta?.('port');
      const total = meta?.limit ?? this.payload.pages.port.total ?? this.payload.quotas?.portMapping?.total ?? rows.length;
      const used = meta?.used ?? rows.length;
      this.payload.pages.port.rows = rows;
      if (meta) this.payload.pages.port.meta = meta;
      if (options.silent) {
        return rows;
      }

      this.payload.pages.port.total = total;
      this.payload.pages.port.quotaLabel = buildPortQuotaLabel(used, total);

      if (this.payload.quotas?.portMapping) {
        this.payload.quotas.portMapping.used = used;
        this.payload.quotas.portMapping.total = total;
      }

      if (Array.isArray(this.payload.quickLinks)) {
        this.syncQuickLinkSubtitle('port', buildPortQuickSubtitle(used, total));
      }

      return rows;
    },
    syncSnapshots(rows) {
      if (!this.payload?.pages?.snapshot) {
        return rows;
      }

      const total = this.payload.pages.snapshot.total ?? this.payload.quotas?.snapshot?.total ?? rows.length;
      this.payload.pages.snapshot.rows = rows;
      this.payload.pages.snapshot.total = total;
      this.payload.pages.snapshot.quotaLabel = buildSnapshotQuotaLabel(rows.length, total);

      if (this.payload.quotas?.snapshot) {
        this.payload.quotas.snapshot.used = rows.length;
        this.payload.quotas.snapshot.total = total;
      }

      this.syncQuickLinkSubtitle('snapshot', buildQuickSubtitle(rows.length, total));
      return rows;
    },
    syncBackups(rows) {
      if (!this.payload?.pages?.backup) {
        return rows;
      }

      const total = this.payload.pages.backup.total ?? this.payload.quotas?.backup?.total ?? rows.length;
      this.payload.pages.backup.rows = rows;
      this.payload.pages.backup.total = total;
      this.payload.pages.backup.quotaLabel = buildBackupQuotaLabel(rows.length, total);

      if (this.payload.quotas?.backup) {
        this.payload.quotas.backup.used = rows.length;
        this.payload.quotas.backup.total = total;
      }

      this.syncQuickLinkSubtitle('backup', buildQuickSubtitle(rows.length, total));
      return rows;
    },
    syncFirewallRules(rows) {
      if (!this.payload?.pages?.strategy) {
        return rows;
      }

      this.payload.pages.strategy.rows = rows;
      const meta = mmuiApi.dashboard.getNetworkRuleMeta?.('firewall');
      if (meta) this.payload.pages.strategy.meta = meta;
      this.payload.pages.strategy.count = rows.length;

      if (this.payload.quotas?.firewall) {
        this.payload.quotas.firewall.used = rows.length;
      }

      this.syncQuickLinkSubtitle('firewall', buildCountSubtitle(rows.length));
      return rows;
    },
    syncDomainWhitelist(rows) {
      if (!this.payload?.pages?.site) {
        return rows;
      }

      this.payload.pages.site.rows = rows;
      const meta = mmuiApi.dashboard.getNetworkRuleMeta?.('domain');
      if (meta) {
        this.payload.pages.site.meta = meta;
        if (meta.limit !== null) this.payload.pages.site.total = meta.limit;
        if (this.payload.quotas?.domain) this.payload.quotas.domain.used = meta.used;
      }
      this.payload.pages.site.used = meta?.used ?? rows.length;
      return rows;
    },
    mergePayloadPreservingMonitors(payload) {
      if (!payload) {
        return payload;
      }

      const sameInstance = String(this.payload?.host?.id ?? '') === String(payload?.host?.id ?? '');
      const currentMonitors = sameInstance ? this.payload?.monitors : payload.monitors;
      const hasIncomingMonitors = ['cpu', 'memory', 'network', 'labels'].some((key) => (
        Array.isArray(payload?.monitors?.[key]) && payload.monitors[key].length > 0
      ));

      this.payload = {
        ...payload,
        monitors: hasIncomingMonitors ? payload.monitors : currentMonitors,
      };

      return this.payload;
    },
    mergeMonitorSample(sample) {
      if (!this.payload?.monitors || !sample) {
        return sample;
      }

      ['cpu', 'memory', 'io', 'network', 'networkDown', 'labels'].forEach((key) => {
        const current = Array.isArray(this.payload.monitors[key]) ? this.payload.monitors[key] : [];
        const incoming = Array.isArray(sample[key]) ? sample[key] : [];
        this.payload.monitors[key] = [...current, ...incoming].slice(-24);
      });

      return sample;
    },
    async load() {
      this.loading = true;

      try {
        this.payload = await mmuiApi.dashboard.getHomePayload({ snapshot: true });
        this.ready = true;
      } finally {
        this.loading = false;
      }
    },
    async refreshPortMappings(options = {}) {
      const rows = await mmuiApi.dashboard.refreshPortMappings();
      return this.syncPortMappings(rows, options);
    },
    async createPortMapping(input, options = {}) {
      await mmuiApi.dashboard.createPortMapping(input);
      return this.refreshPortMappings(options);
    },
    async updatePortMapping(id, input) {
      return this.syncPortMappings(await mmuiApi.dashboard.updatePortMapping(id, input));
    },
    async deletePortMappings(ids, options = {}) {
      const rows = await mmuiApi.dashboard.deletePortMappings(ids);
      return this.syncPortMappings(rows, options);
    },
    async generatePortMappingCandidate(keywords = '') {
      return mmuiApi.dashboard.generatePortMappingCandidate(keywords);
    },
    async findPortMappingCandidates(keywords = '') {
      return mmuiApi.dashboard.findPortMappingCandidates(keywords);
    },
    async refreshSnapshots() {
      const rows = await mmuiApi.dashboard.refreshSnapshots();
      return this.syncSnapshots(rows);
    },
    async createSnapshot() {
      await mmuiApi.dashboard.createSnapshot();
      return this.refreshSnapshots();
    },
    async restoreSnapshot(id) {
      await mmuiApi.dashboard.restoreSnapshot(id);
      return this.refreshSnapshots();
    },
    async deleteSnapshot(id) {
      const rows = await mmuiApi.dashboard.deleteSnapshot(id);
      return this.syncSnapshots(rows);
    },
    async deleteSnapshots(ids) {
      const rows = await mmuiApi.dashboard.deleteSnapshots(ids);
      return this.syncSnapshots(rows);
    },
    async refreshBackups() {
      const rows = await mmuiApi.dashboard.refreshBackups();
      return this.syncBackups(rows);
    },
    async createBackup() {
      await mmuiApi.dashboard.createBackup();
      return this.refreshBackups();
    },
    async restoreBackup(id) {
      await mmuiApi.dashboard.restoreBackup(id);
      return this.refreshBackups();
    },
    async deleteBackup(id) {
      const rows = await mmuiApi.dashboard.deleteBackup(id);
      return this.syncBackups(rows);
    },
    async deleteBackups(ids) {
      const rows = await mmuiApi.dashboard.deleteBackups(ids);
      return this.syncBackups(rows);
    },
    async refreshFirewallRules() {
      const rows = await mmuiApi.dashboard.refreshFirewallRules();
      return this.syncFirewallRules(rows);
    },
    async createFirewallRule(input) {
      await mmuiApi.dashboard.createFirewallRule(input);
      return this.refreshFirewallRules();
    },
    async updateFirewallRule(id, input) {
      return this.syncFirewallRules(await mmuiApi.dashboard.updateFirewallRule(id, input));
    },
    async deleteFirewallRule(id) {
      const rows = await mmuiApi.dashboard.deleteFirewallRule(id);
      return this.syncFirewallRules(rows);
    },
    async deleteFirewallRules(ids) {
      const rows = await mmuiApi.dashboard.deleteFirewallRules(ids);
      return this.syncFirewallRules(rows);
    },
    async refreshDomainWhitelist() {
      const rows = await mmuiApi.dashboard.refreshDomainWhitelist();
      return this.syncDomainWhitelist(rows);
    },
    async createDomainWhitelist(input) {
      await mmuiApi.dashboard.createDomainWhitelist(input);
      return this.refreshDomainWhitelist();
    },
    async updateDomainWhitelist(id, input) {
      return this.syncDomainWhitelist(await mmuiApi.dashboard.updateDomainWhitelist(id, input));
    },
    async deleteDomainWhitelist(id) {
      const rows = await mmuiApi.dashboard.deleteDomainWhitelist(id);
      return this.syncDomainWhitelist(rows);
    },
    async deleteDomainWhitelists(ids) {
      const rows = await mmuiApi.dashboard.deleteDomainWhitelists(ids);
      return this.syncDomainWhitelist(rows);
    },
    async refreshFromPhp(options = {}) {
      this.loading = true;

      try {
        const payload = await mmuiApi.dashboard.refreshEmbeddedPayload(options);
        if (payload) {
          this.mergePayloadPreservingMonitors(payload);
        }
      } finally {
        this.loading = false;
      }
    },
    async refreshState() {
      const host = this.payload?.host;
      const result = await mmuiApi.dashboard.refreshState();
      const currentHost = this.payload?.host;
      if (!result || !currentHost || currentHost.id !== host?.id) return result;
      if (result.status) {
        currentHost.status = result.status;
        currentHost.powerState = result.powerState || currentHost.powerState;
        currentHost.state = result.state ?? currentHost.state;
      }
      if (typeof result.remoteAddress === 'string' && currentHost.remoteAddress !== result.remoteAddress) {
        currentHost.remoteAddress = result.remoteAddress;
        for (const method of this.payload.pages?.vnc?.primaryMethods ?? []) {
          if (method.key === 'rdp' || method.key === 'ssh') method.enabled = Boolean(result.remoteAddress);
        }
      }
      return result;
    },
    async refreshMonitor() {
      const id = this.host.id;
      if (monitorRequest?.id === id) return monitorRequest.result;
      const request = { id };
      monitorRequest = request;
      request.result = Promise.resolve().then(() => mmuiApi.dashboard.refreshMonitor()).then((sample) => {
        if (this.host.id === id) {
          this.monitorError = '';
          this.monitorSampleMissing = !sample?.labels?.length;
          this.mergeMonitorSample(sample);
        }
        return sample;
      }).catch((error) => {
        if (this.host.id === id) this.monitorError = error?.message || '无法读取节点监控。';
        throw error;
      }).finally(() => {
        if (monitorRequest === request) monitorRequest = null;
      });
      return request.result;
    },
    async getThumbnail(options) {
      return mmuiApi.dashboard.getThumbnail(options);
    },
    async getMonitorHistory(metric) {
      return mmuiApi.dashboard.getMonitorHistory(metric);
    },
    async powerAction(action) {
      const payload = await mmuiApi.dashboard.powerAction(action);
      if (payload) {
        this.mergePayloadPreservingMonitors(payload);
      }
      return payload;
    },
    async reinstallSystem(input) {
      const payload = await mmuiApi.dashboard.reinstallSystem(input);
      if (payload) {
        this.mergePayloadPreservingMonitors(payload);
      }
      return payload;
    },
    async refreshReinstallOptions() {
      if (!mmuiApi.dashboard.refreshReinstallOptions) return this.pages?.reinstall?.cards || [];
      const cards = await mmuiApi.dashboard.refreshReinstallOptions();
      if (this.payload?.pages?.reinstall) this.payload.pages.reinstall.cards = cards;
      return cards;
    },
    async setBootMode(input) {
      const payload = await mmuiApi.dashboard.setBootMode(input);
      if (payload) {
        this.mergePayloadPreservingMonitors(payload);
      }
      return payload;
    },
    async setMountedIso(iso) {
      const payload = await mmuiApi.dashboard.setMountedIso(iso);
      if (payload) this.mergePayloadPreservingMonitors(payload);
      return payload;
    },
    async refreshIsoOptions(requestOptions) {
      if (!mmuiApi.dashboard.refreshIsoOptions) return this.payload?.pages?.iso?.isoOptions ?? [];
      const id = this.host?.id;
      const result = await mmuiApi.dashboard.refreshIsoOptions(requestOptions);
      const options = Array.isArray(result) ? result : result?.items;
      if (this.host?.id !== id || !this.payload?.pages?.iso) return options ?? [];
      this.payload.pages.iso.isoListSupported = result?.supported !== false;
      this.payload.pages.iso.isoOptions = Array.isArray(options) ? [...options] : [];
      return this.payload.pages.iso.isoOptions;
    },
    async updateSystemPassword(password) {
      const payload = await mmuiApi.dashboard.updateSystemPassword(password);
      if (payload) {
        this.mergePayloadPreservingMonitors(payload);
      }
      return payload;
    },
    async getCredentials() {
      if (this.hasCredentialsApi) return mmuiApi.dashboard.getCredentials();
      const { panelPassword, systemPassword } = this.host;
      return { panelPassword, systemPassword };
    },
    async updatePanelPassword(panelPassword) {
      const payload = await mmuiApi.dashboard.updatePanelPassword(panelPassword);
      if (payload) {
        this.mergePayloadPreservingMonitors(payload);
      }
      return payload;
    },
    async syncTime(enabled) {
      const payload = await mmuiApi.dashboard.syncTime(enabled);
      if (payload) {
        this.mergePayloadPreservingMonitors(payload);
      }
      return payload;
    },
    async openVnc(kind) {
      return mmuiApi.dashboard.openVnc(kind);
    },
  },
});
}

const useDefaultDashboardStore = defineDashboardStore('dashboard', defaultApi);

export function createDashboardScope(api) {
  return defineDashboardStore(`dashboard-${++nextDashboardId}`, api);
}

export function useDashboardStore() {
  return inject(dashboardScope, useDefaultDashboardStore)();
}
