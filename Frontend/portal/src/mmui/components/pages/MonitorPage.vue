<template>
  <section ref="pageRootRef" class="monitor-page">
    <a-row :gutter="[0, 0]">
      <a-col :span="24">
        <div class="monitor-page__header-shell">
          <a-flex class="monitor-page__header" align="center" justify="space-between">
            <div class="monitor-page__title">监控</div>
            <a-flex class="monitor-page__summary" align="center" :gap="12">
              <span class="monitor-page__summary-label">监控项</span>
              <span class="monitor-page__summary-value">{{ monitorCards.length }}</span>
              <span class="monitor-page__summary-hint">{{ latestLabel || '待采样' }}</span>
              <a-tooltip title="实时监控 CPU、内存、磁盘 IO 和网络吞吐；刷新会拉取当前实例的采样。">
                <a-button class="monitor-page__summary-help" type="text" shape="circle" aria-label="监控说明">
                  <InfoCircleOutlined />
                </a-button>
              </a-tooltip>
              <a-tooltip v-if="store.hasThumbnailApi" title="云主机屏幕">
                <a-button class="monitor-page__summary-help" type="text" shape="circle" aria-label="云主机屏幕" @click="openDetail('screen')">
                  <DesktopOutlined />
                </a-button>
              </a-tooltip>
              <a-tooltip v-if="historyAvailable" title="历史监控">
                <a-button class="monitor-page__summary-help" type="text" shape="circle" aria-label="历史监控" @click="openDetail('history')">
                  <LineChartOutlined />
                </a-button>
              </a-tooltip>
              <a-tooltip title="刷新">
                <a-button
                  class="monitor-page__summary-help"
                  type="text"
                  shape="circle"
                  aria-label="刷新监控"
                  :disabled="isActionLoading('monitor:refresh')"
                  @click="refreshSummary"
                >
                  <LoadingOutlined v-if="isActionLoading('monitor:refresh')" />
                  <ReloadOutlined v-else />
                </a-button>
              </a-tooltip>
            </a-flex>
          </a-flex>
        </div>
      </a-col>

      <a-col :span="24">
        <a-alert v-if="store.monitorError || store.monitorSampleMissing"
          class="monitor-page__notice"
          :message="store.monitorError ? `监控读取失败：${store.monitorError}` : '节点暂未返回实时采样'"
          type="warning"
          show-icon
        />
        <a-alert v-else
          class="monitor-page__notice"
          message="这里可以查看实例当前的 CPU、内存、磁盘和网络使用情况。"
          type="info"
          show-icon
          closable
        />
      </a-col>

      <a-col :span="24">
        <div class="monitor-page__aurora-grid" :class="{ 'is-compact': compactMode }">
          <article class="monitor-page__remote-panel">
            <div class="monitor-page__panel-title">远程信息</div>

            <div class="monitor-page__remote-layout">
              <div class="monitor-page__remote-list">
                <div
                  v-for="item in remoteRows"
                  :key="item.label"
                  class="monitor-page__remote-row"
                >
                  <span>{{ item.label }}</span>
                  <strong
                    v-if="item.tone"
                    class="monitor-page__remote-status"
                    :class="`is-${item.tone}`"
                  >
                    <i></i>
                    {{ item.value }}
                  </strong>
                  <strong v-else :class="{ 'is-mono': item.mono }">{{ item.value }}</strong>
                </div>
              </div>

              <div class="monitor-page__remote-gauge">
                <div class="monitor-page__gauge-stage" :style="{ '--gauge-color': performanceColor }">
                  <svg viewBox="0 0 220 156" role="img" aria-label="系统表现">
                    <path class="monitor-page__gauge-track" d="M 34 108 A 76 76 0 0 1 186 108" />
                    <path
                      class="monitor-page__gauge-progress"
                      d="M 34 108 A 76 76 0 0 1 186 108"
                      pathLength="100"
                      :stroke-dasharray="`${hasPerformanceSample ? animatedPerformanceScore : 0} 100`"
                    />
                    <text class="monitor-page__gauge-score" x="110" y="90" text-anchor="middle">
                      {{ hasPerformanceSample ? animatedPerformanceScore : '—' }}
                    </text>
                  </svg>
                  <div class="monitor-page__gauge-copy">
                    <strong>{{ performanceLabel }}</strong>
                    <span>系统表现</span>
                  </div>
                </div>
              </div>
            </div>
          </article>

          <article
            v-for="item in monitorCards"
            :key="item.key"
            class="monitor-page__chart-card"
          >
            <div class="monitor-page__chart-head">
              <div class="monitor-page__chart-title">
                <span class="monitor-page__chart-icon" aria-hidden="true">
                  <img :src="item.icon" alt="" />
                </span>
                <span>{{ item.title }}</span>
              </div>
              <span class="monitor-page__chart-unit">{{ item.unit }}</span>
            </div>

            <div class="monitor-page__chart-meta">
              <strong>{{ item.currentText }}</strong>
              <span>{{ item.hintText }}</span>
            </div>

            <div
              :ref="(el) => setChartRef(item.key, el)"
              class="monitor-page__chart-canvas"
            ></div>
          </article>

          <article v-if="store.hasThumbnailApi" ref="previewElement" class="monitor-page__preview">
            <a-flex align="center" justify="space-between" wrap="wrap" :gap="12">
              <h2 class="monitor-page__panel-title monitor-page__preview-title">云主机屏幕</h2>
              <a-space>
                <span v-if="lastFrameAt" class="monitor-page__summary-hint">{{ lastFrameAt }}</span>
                <a-button :loading="screenLoading" @click="loadScreen">刷新</a-button>
                <a-button :disabled="!thumbnail" @click="openDetail('screen')">放大</a-button>
              </a-space>
            </a-flex>
            <a-alert v-if="screenError" class="monitor-page__preview-alert" :message="screenError" type="warning" show-icon />
            <div class="monitor-page__detail-screen monitor-page__preview-frame" :aria-busy="screenLoading">
              <button
                v-if="thumbnail"
                type="button"
                class="monitor-page__preview-open"
                aria-label="放大云主机屏幕"
                @click="openDetail('screen')"
              >
                <img :src="thumbnail" alt="云主机当前屏幕" @error="handleScreenImageError" />
              </button>
              <a-spin v-else-if="screenLoading" />
              <a-empty v-else-if="!screenError" :description="screenRequested ? '节点暂未返回屏幕图片' : '等待加载屏幕'" />
            </div>
          </article>
        </div>
      </a-col>
    </a-row>
    <a-modal
      v-model:open="detailOpen"
      :title="detailType === 'screen' ? '云主机屏幕' : '历史监控'"
      :footer="null"
      :width="760"
      centered
    >
      <a-flex class="monitor-page__detail-toolbar" justify="space-between" align="center" wrap="wrap" :gap="12">
        <span v-if="detailType === 'screen'">每 20 秒刷新</span>
        <a-radio-group v-else v-model:value="historyMetric" button-style="solid">
          <a-radio-button value="cpu">CPU</a-radio-button>
          <a-radio-button value="memory">内存</a-radio-button>
          <a-radio-button value="network">网络</a-radio-button>
        </a-radio-group>
        <a-button
          :loading="detailType === 'screen' ? screenLoading : detailLoading"
          @click="detailType === 'screen' ? loadScreen() : loadHistory()"
        >刷新</a-button>
      </a-flex>
      <template v-if="detailType === 'screen'">
        <a-alert v-if="screenError" :message="screenError" type="warning" show-icon />
        <div class="monitor-page__detail-screen" :aria-busy="screenLoading">
          <img v-if="thumbnail" :src="thumbnail" alt="云主机当前屏幕" @error="handleScreenImageError" />
          <a-spin v-else-if="screenLoading" />
          <a-empty v-else-if="!screenError" :description="screenRequested ? '节点暂未返回屏幕图片' : '等待加载屏幕'" />
        </div>
      </template>
      <template v-else>
        <a-alert v-if="detailError" :message="detailError" type="error" show-icon />
        <a-spin :spinning="detailLoading">
          <div v-if="history.length" ref="historyElement" class="monitor-page__detail-history"></div>
          <a-empty v-else-if="!detailLoading && !detailError" description="节点暂无历史采样" />
        </a-spin>
      </template>
    </a-modal>
  </section>
</template>

<script setup>
import {
  DesktopOutlined,
  InfoCircleOutlined,
  LineChartOutlined,
  LoadingOutlined,
  ReloadOutlined,
} from '@ant-design/icons-vue';
import { message } from 'ant-design-vue';
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import * as echarts from 'echarts';
import { useCompactPageMode } from '@/components/pages/useCompactPageMode';
import { useDashboardStore } from '@/stores/dashboard';
import { useThemeMode } from '@/composables/useThemeMode';
import { useActionLocks } from '@/composables/useActionLocks';
import { useConsoleContext } from '@/composables/useConsoleContext';
import cpuIcon from '@/assets/iconly-glass/cpu.svg';
import diskIcon from '@/assets/iconly-glass/Disk.svg';
import memoryIcon from '@/assets/iconly-glass/memory.svg';
import networkIcon from '@/assets/iconly-glass/network.svg';

const { pageRootRef, compactMode } = useCompactPageMode(980);
const store = useDashboardStore();
const { mode } = useThemeMode();
const { active } = useConsoleContext();
const { isActionLoading, runWithActionLoading } = useActionLocks();
const chartElements = new Map();
const charts = new Map();
let chartObserver;
const detailOpen = ref(false);
const detailType = ref('screen');
const detailLoading = ref(false);
const detailError = ref('');
const thumbnail = ref('');
const previewElement = ref(null);
const previewVisible = ref(false);
const documentVisible = ref(!document.hidden);
const screenLoading = ref(false);
const screenError = ref('');
const screenRequested = ref(false);
const lastFrameAt = ref('');
const history = ref([]);
const historyMetric = ref('cpu');
const historyElement = ref(null);
let historyChart;
let detailVersion = 0;
let screenTimer;
let screenRequest;
let previewObserver;
const animatedMetricValues = ref({
  cpu: 0,
  memory: 0,
  io: 0,
  network: 0,
});
const animatedPerformanceScore = ref(0);
const hasPlayedPerformanceIntro = ref(false);
let metricAnimationFrame = 0;
let performanceAnimationFrame = 0;

const host = computed(() => store.host || {});
const historyAvailable = computed(() => store.hasMonitorHistoryApi && host.value.monitorHistorySupported === true);
const shouldPollScreen = computed(() => Boolean(host.value.id && active.value && documentVisible.value && store.hasThumbnailApi
  && (previewVisible.value || (detailOpen.value && detailType.value === 'screen'))));
const statusText = computed(() => host.value.status || '未知');
const statusTone = computed(() => {
  const state = String(host.value.powerState || '').toLowerCase();
  const status = String(statusText.value || '');
  if (
    ['pending', 'starting', 'stopping', 'rebooting', 'reinstalling'].includes(state)
    || status.includes('开机')
    || status.includes('启动')
    || status.includes('关机中')
    || status.includes('重启')
    || status.includes('重装')
    || status.includes('处理中')
    || status.includes('等待')
  ) {
    return 'warning';
  }
  if (state === 'running') return 'success';
  if (state === 'stopped') return 'danger';
  return 'neutral';
});
const latestCpu = computed(() => store.monitors.cpu?.at(-1));
const latestMemory = computed(() => store.monitors.memory?.at(-1));
const latestNetwork = computed(() => store.monitors.network?.at(-1));
const latestNetworkDown = computed(() => store.monitors.networkDown?.at(-1));
const networkSamples = computed(() => [...(store.monitors.network || []), ...(store.monitors.networkDown || [])].filter(Number.isFinite));
const networkPeak = computed(() => networkSamples.value.length ? Math.max(...networkSamples.value) : null);
const latestLabel = computed(() => {
  const labels = store.monitors.labels || [];
  return labels[labels.length - 1] || '';
});

const ioValues = computed(() => store.monitors.io || []);
const latestIo = computed(() => ioValues.value.at(-1));
const ioPeak = computed(() => Math.max(0, ...ioValues.value.filter(Number.isFinite)));
const hasIoSample = computed(() => Number.isFinite(latestIo.value));
const hasPerformanceSample = computed(() => Number.isFinite(latestCpu.value) && Number.isFinite(latestMemory.value));

const performanceScore = computed(() => {
  if (!hasPerformanceSample.value) return 0;
  const metrics = [
    [latestCpu.value, 0.38],
    [latestMemory.value, 0.34],
    ...(Number.isFinite(latestNetwork.value) ? [[Math.round(latestNetwork.value / 3), 0.16]] : []),
    ...(hasIoSample.value ? [[Math.round(latestIo.value / 5), 0.12]] : []),
  ];
  return Math.round(metrics.reduce((sum, [load, weight]) => sum + Math.max(0, 100 - load) * weight, 0)
    / metrics.reduce((sum, [, weight]) => sum + weight, 0));
});
const performanceLabel = computed(() => {
  if (!hasPerformanceSample.value) return '待采样';
  if (performanceScore.value >= 80) return '优';
  if (performanceScore.value >= 65) return '良';
  if (performanceScore.value >= 50) return '中';
  return '警惕';
});
const performanceColor = computed(() => {
  if (performanceScore.value >= 80) return '#22c55e';
  if (performanceScore.value >= 65) return readThemeVar('--mmui-accent-blue', '#4460ff');
  if (performanceScore.value >= 50) return '#f59e0b';
  return '#ef4444';
});

const remoteRows = computed(() => ([
  { label: '实例状态', value: statusText.value, tone: statusTone.value },
  { label: '虚拟方案', value: host.value.virtualType || '-' },
  { label: '远程地址', value: host.value.remoteAddress || '-', mono: true },
  { label: '到期时间', value: host.value.expireDate || '-' },
]));

const monitorCards = computed(() => ([
  {
    key: 'cpu',
    title: 'CPU 使用率',
    unit: '%',
    color: '#22c55e',
    icon: cpuIcon,
    values: store.monitors.cpu || [],
    currentText: Number.isFinite(latestCpu.value) ? `${animatedMetricValues.value.cpu}%` : '—',
    hintText: `${host.value.cpu || 0} 核`,
  },
  {
    key: 'memory',
    title: '内存 使用率',
    unit: '%',
    color: readThemeVar('--mmui-accent-blue', '#4460ff'),
    icon: memoryIcon,
    values: store.monitors.memory || [],
    currentText: Number.isFinite(latestMemory.value) ? `${animatedMetricValues.value.memory}%` : '—',
    hintText: `${host.value.memory || 0} GB`,
  },
  {
    key: 'io',
    title: '磁盘 IO',
    unit: 'MB/s',
    color: '#f59e0b',
    icon: diskIcon,
    values: ioValues.value,
    currentText: hasIoSample.value ? `${animatedMetricValues.value.io} MB/s` : '—',
    hintText: hasIoSample.value ? `峰值 ${ioPeak.value} MB/s` : '节点暂无磁盘采样',
  },
  {
    key: 'network',
    title: '网络 吞吐',
    unit: 'KB/s',
    color: '#8b5cf6',
    icon: networkIcon,
    values: store.monitors.network || [],
    secondaryValues: store.monitors.networkDown || [],
    currentText: Number.isFinite(latestNetwork.value) ? `${animatedMetricValues.value.network} KB/s` : '—',
    hintText: Number.isFinite(latestNetworkDown.value)
      ? `下行 ${latestNetworkDown.value} KB/s`
      : networkPeak.value === null ? '节点暂无网络采样' : `峰值 ${networkPeak.value} KB/s`,
  },
]));

const chartDataKey = computed(() => JSON.stringify({
  labels: store.monitors.labels || [],
  cpu: store.monitors.cpu || [],
  memory: store.monitors.memory || [],
  network: store.monitors.network || [],
  networkDown: store.monitors.networkDown || [],
  io: ioValues.value,
}));

watch(
  chartDataKey,
  async () => {
    await nextTick();
    animateMetricReadouts();
    animatePerformanceIndicator();
    renderCharts();
  },
);
watch(mode, () => nextTick(() => {
  renderCharts();
  renderHistory();
}));

async function refreshSummary() {
  await runWithActionLoading('monitor:refresh', async () => {
    try {
      const sample = await store.refreshMonitor();
      if (sample?.labels?.length) message.success('监控已刷新');
    } catch (error) {
      message.error(error?.message || '监控刷新失败');
    }
  });
}

function openDetail(type) {
  detailType.value = type;
  detailOpen.value = true;
}

async function loadScreen() {
  if (!active.value || !documentVisible.value || !host.value.id || screenRequest) return;
  const controller = new AbortController();
  screenRequest = controller;
  screenLoading.value = true;
  screenError.value = '';
  try {
    const value = await store.getThumbnail({ signal: controller.signal });
    if (screenRequest !== controller) return;
    thumbnail.value = value;
    lastFrameAt.value = value ? new Date().toLocaleTimeString('zh-CN', { hour12: false }) : '';
    screenRequested.value = true;
  } catch (error) {
    if (screenRequest === controller) {
      screenError.value = error?.message || '屏幕读取失败，请刷新重试。';
      screenRequested.value = true;
    }
  } finally {
    if (screenRequest === controller) {
      screenRequest = null;
      screenLoading.value = false;
    }
  }
}

function handleScreenImageError(event) {
  if (event.currentTarget.getAttribute('src') !== thumbnail.value) return;
  thumbnail.value = '';
  lastFrameAt.value = '';
  screenError.value = '节点返回的屏幕图片无法显示，请刷新重试。';
}

function stopScreenPolling() {
  window.clearInterval(screenTimer);
  screenRequest?.abort();
  screenRequest = null;
  screenLoading.value = false;
}

function onVisibilityChange() {
  documentVisible.value = !document.hidden;
}

async function loadHistory() {
  if (!active.value || !detailOpen.value || detailType.value !== 'history') return;
  const version = ++detailVersion;
  detailLoading.value = true;
  detailError.value = '';
  try {
    const value = await store.getMonitorHistory(historyMetric.value);
    if (detailVersion === version) history.value = value;
  } catch (error) {
    if (detailVersion === version) detailError.value = error?.message || '加载失败，请重试。';
  } finally {
    if (detailVersion === version) detailLoading.value = false;
  }
}

function renderHistory() {
  if (!historyElement.value || !history.value.length || !detailOpen.value) return;
  if (historyChart?.getDom() !== historyElement.value) {
    historyChart?.dispose();
    historyChart = echarts.init(historyElement.value);
  }
  const network = historyMetric.value === 'network';
  const names = network ? ['上行', '下行'] : [historyMetric.value === 'cpu' ? 'CPU' : '内存'];
  historyChart.setOption({
    textStyle: { color: readThemeVar('--mmui-text-muted', '#8c8c8c') },
    color: ['#4460ff', '#22c55e'],
    tooltip: { trigger: 'axis' },
    legend: { data: names },
    grid: { left: 64, right: 24, top: 42, bottom: 58 },
    xAxis: { type: 'time' },
    yAxis: { type: 'value', name: network ? 'KB/s' : '%', min: 0 },
    dataZoom: [{ type: 'inside' }, { type: 'slider', bottom: 8, height: 18 }],
    series: names.map((name, index) => ({
      name, type: 'line', showSymbol: false, data: history.value.map((point) => [point[0], point[index + 1]]),
    })),
  }, true);
  historyChart.resize();
}

watch([detailOpen, detailType, historyMetric, active, () => host.value.id], ([open, type, _metric, isActive, instanceId]) => {
  detailVersion += 1;
  historyChart?.dispose();
  historyChart = undefined;
  detailLoading.value = false;
  detailError.value = '';
  history.value = [];
  if (open && type === 'history' && isActive && instanceId) loadHistory();
});
watch([shouldPollScreen, () => host.value.id, active], ([enabled, id, isActive], [, previousId]) => {
  stopScreenPolling();
  if (id !== previousId || !isActive) {
    thumbnail.value = '';
    screenError.value = '';
    screenRequested.value = false;
    lastFrameAt.value = '';
  }
  if (!enabled) return;
  loadScreen();
  screenTimer = window.setInterval(loadScreen, 20000);
});
watch(previewElement, (element) => {
  previewObserver?.disconnect();
  if (!element) {
    previewVisible.value = false;
  } else if (typeof IntersectionObserver === 'undefined') {
    previewVisible.value = true;
  } else {
    previewObserver = new IntersectionObserver(([entry]) => {
      previewVisible.value = Boolean(entry?.isIntersecting);
    });
    previewObserver.observe(element);
  }
});
watch([history, historyElement], () => nextTick(renderHistory));
onBeforeUnmount(() => {
  detailVersion += 1;
  stopScreenPolling();
  previewObserver?.disconnect();
  document.removeEventListener('visibilitychange', onVisibilityChange);
  historyChart?.dispose();
});

function readThemeVar(name, fallback) {
  if (typeof window === 'undefined') {
    return fallback;
  }

  const themeRoot = document.querySelector('.mmui-theme-root');
  const value = getComputedStyle(themeRoot || document.documentElement).getPropertyValue(name).trim();
  return value || fallback;
}

function setChartRef(key, el) {
  // Vue re-invokes function refs on every patch, including preview visibility
  // and animated numbers. Only bind the element here; data drives setOption.
  if (el) chartElements.set(key, el);
  else chartElements.delete(key);
}

function renderCharts() {
  monitorCards.value.forEach((item) => renderMetricChart(item));
}

function renderMetricChart(item) {
  const el = chartElements.get(item.key);
  if (!el) {
    return;
  }

  let chart = charts.get(item.key);
  if (!chart) {
    chart = echarts.init(el);
    charts.set(item.key, chart);
  }

  const axisColor = readThemeVar('--mmui-text-muted', '#8c8c8c');
  const splitLineColor = readThemeVar('--mmui-shell-border', '#f0f0f0');

  const visibleValues = getVisibleChartValues(item);
  const visibleLabels = getVisibleChartLabels(item);

  chart.setOption({
    animation: true,
    animationDuration: 420,
    animationDurationUpdate: 620,
    animationEasing: 'cubicOut',
    animationEasingUpdate: 'cubicOut',
    grid: {
      left: 8,
      right: 14,
      top: 14,
      bottom: 6,
      containLabel: true,
    },
    tooltip: {
      trigger: 'axis',
      appendToBody: false,
      confine: true,
      backgroundColor: readThemeVar('--mmui-card-surface', '#161616'),
      borderColor: readThemeVar('--mmui-shell-border', '#2a2a2a'),
      textStyle: {
        color: readThemeVar('--mmui-card-title', '#d0d0d0'),
        fontSize: 12,
      },
      position(point, params, dom, rect, size) {
        const gap = 10;
        const viewWidth = size.viewSize[0];
        const viewHeight = size.viewSize[1];
        const boxWidth = size.contentSize[0];
        const boxHeight = size.contentSize[1];
        const preferredY = point[1] - boxHeight - gap;
        const nextY = preferredY >= gap ? preferredY : point[1] + gap;
        const x = Math.min(Math.max(gap, point[0] + gap), Math.max(gap, viewWidth - boxWidth - gap));
        const y = Math.min(Math.max(gap, nextY), Math.max(gap, viewHeight - boxHeight - gap));
        return [x, y];
      },
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: visibleLabels,
      axisLine: { show: false },
      axisTick: { show: false },
      axisLabel: {
        color: axisColor,
        fontSize: 11,
        hideOverlap: true,
      },
    },
    yAxis: {
      type: 'value',
      splitNumber: 4,
      axisLine: { show: false },
      axisTick: { show: false },
      splitLine: {
        lineStyle: {
          color: splitLineColor,
          opacity: 0.38,
        },
      },
      axisLabel: {
        color: axisColor,
        fontSize: 11,
      },
    },
    series: [
      {
        data: visibleValues,
        name: item.secondaryValues?.some(Number.isFinite) ? '上行' : item.title,
        type: 'line',
        smooth: true,
        showSymbol: false,
        animation: true,
        animationDurationUpdate: 620,
        animationEasingUpdate: 'cubicOut',
        lineStyle: {
          width: 2.4,
          color: item.color,
          shadowBlur: 8,
          shadowColor: `${item.color}42`,
        },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: `${item.color}30` },
            { offset: 0.58, color: `${item.color}12` },
            { offset: 1, color: `${item.color}02` },
          ]),
        },
      },
      ...(item.secondaryValues?.some(Number.isFinite) ? [{
        name: '下行', data: item.secondaryValues, type: 'line', smooth: true, showSymbol: false,
        lineStyle: { width: 2, color: '#06b6d4' }, itemStyle: { color: '#06b6d4' },
      }] : []),
    ],
  }, {
    replaceMerge: ['series'],
    lazyUpdate: false,
  });
}

function resizeCharts(entries) {
  for (const { target, contentRect } of entries) {
    const chart = echarts.getInstanceByDom(target);
    if (!chart || !contentRect.width || !contentRect.height) continue;
    if (Math.abs(chart.getWidth() - contentRect.width) >= 1 ||
        Math.abs(chart.getHeight() - contentRect.height) >= 1) {
      chart.resize();
    }
  }
}

function getMetricTargets() {
  return {
    cpu: latestCpu.value ?? 0,
    memory: latestMemory.value ?? 0,
    io: latestIo.value ?? 0,
    network: latestNetwork.value ?? 0,
  };
}

function getVisibleChartLabels(item) {
  const labels = store.monitors.labels || [];
  return labels.length ? labels : (item.values || []).map((_, index) => String(index + 1));
}

function getVisibleChartValues(item) {
  const values = item.values;
  return Array.isArray(values) ? values : [];
}

function easeOutCubic(progress) {
  const clamped = Math.max(0, Math.min(1, Number(progress) || 0));
  return 1 - (1 - clamped) ** 3;
}

function syncMetricReadouts({ syncPerformance = true } = {}) {
  const metricTargets = getMetricTargets();

  animatedMetricValues.value = {
    cpu: Math.round(metricTargets.cpu),
    memory: Math.round(metricTargets.memory),
    io: Math.round(metricTargets.io),
    network: Math.round(metricTargets.network),
  };

  if (syncPerformance) {
    animatedPerformanceScore.value = Math.round(performanceScore.value);
  }
}

function animateMetricReadouts() {
  const targets = getMetricTargets();

  if (typeof window === 'undefined') {
    syncMetricReadouts();
    return;
  }

  window.cancelAnimationFrame(metricAnimationFrame);
  const startValues = { ...animatedMetricValues.value };
  const startedAt = window.performance.now();
  const duration = hasPlayedPerformanceIntro.value ? 560 : 700;

  const tick = (now) => {
    const progress = easeOutCubic((now - startedAt) / duration);
    const nextValues = {};

    Object.keys(targets).forEach((key) => {
      const from = Number(startValues[key]) || 0;
      const to = Number(targets[key]) || 0;
      nextValues[key] = Math.round(from + ((to - from) * progress));
    });

    animatedMetricValues.value = nextValues;

    if (progress < 1) {
      metricAnimationFrame = window.requestAnimationFrame(tick);
      return;
    }

    animatedMetricValues.value = {
      cpu: Math.round(targets.cpu),
      memory: Math.round(targets.memory),
      io: Math.round(targets.io),
      network: Math.round(targets.network),
    };
    metricAnimationFrame = 0;
  };

  metricAnimationFrame = window.requestAnimationFrame(tick);
}

function animatePerformanceIndicator() {
  const target = Math.round(performanceScore.value);

  if (typeof window === 'undefined') {
    animatedPerformanceScore.value = target;
    hasPlayedPerformanceIntro.value = true;
    return;
  }

  window.cancelAnimationFrame(performanceAnimationFrame);
  const startValue = hasPlayedPerformanceIntro.value ? Number(animatedPerformanceScore.value) || 0 : 0;

  const start = window.performance.now();
  const duration = hasPlayedPerformanceIntro.value ? 620 : 760;

  const tick = (now) => {
    const progress = easeOutCubic((now - start) / duration);
    animatedPerformanceScore.value = Math.round(startValue + ((target - startValue) * progress));

    if (progress < 1) {
      performanceAnimationFrame = window.requestAnimationFrame(tick);
      return;
    }

    animatedPerformanceScore.value = target;
    hasPlayedPerformanceIntro.value = true;
  };

  performanceAnimationFrame = window.requestAnimationFrame(tick);
}

onMounted(() => {
  syncMetricReadouts({ syncPerformance: false });
  renderCharts();
  animatePerformanceIndicator();
  chartObserver = new ResizeObserver(resizeCharts);
  chartElements.forEach(el => chartObserver.observe(el));
  if (active.value && host.value.id) store.refreshMonitor().catch(() => {});
  document.addEventListener('visibilitychange', onVisibilityChange);
});

watch(historyElement, (element, previous) => {
  if (previous) chartObserver?.unobserve(previous);
  if (element) chartObserver?.observe(element);
});

onBeforeUnmount(() => {
  window.cancelAnimationFrame(metricAnimationFrame);
  window.cancelAnimationFrame(performanceAnimationFrame);
  chartObserver?.disconnect();
  charts.forEach((chart) => chart.dispose());
  charts.clear();
  chartElements.clear();
});
</script>

<style scoped>
.monitor-page__detail-toolbar {
  margin-block: 8px 16px;
  color: var(--mmui-text-muted);
}

.monitor-page__detail-screen {
  min-height: 240px;
  display: grid;
  place-items: center;
}

.monitor-page__detail-screen img {
  display: block;
  max-width: 100%;
  max-height: 65vh;
  border-radius: 8px;
}

.monitor-page__preview {
  grid-column: 1 / -1;
  min-width: 0;
  padding: var(--monitor-card-padding);
  border-radius: 10px;
  background: var(--mmui-card-surface);
}

.monitor-page__preview-title {
  margin: 0;
}

.monitor-page__preview-alert {
  margin-top: var(--monitor-page-gap);
}

.monitor-page__preview-frame {
  margin-top: var(--monitor-page-gap);
  border: 1px solid var(--mmui-shell-border);
  border-radius: 8px;
}

.monitor-page__preview-open {
  display: block;
  max-width: 100%;
  padding: 0;
  border: 0;
  border-radius: 8px;
  background: transparent;
  cursor: zoom-in;
}

.monitor-page__preview-open img {
  max-height: 320px;
}

.monitor-page__detail-history {
  height: 340px;
}

.monitor-page {
  --monitor-page-gap: var(--mmui-space-2);
  --monitor-card-padding: var(--mmui-card-padding);
  --monitor-card-padding-sm: var(--mmui-card-padding-sm);
  --monitor-card-head-height: var(--mmui-card-head-height);
  --monitor-row-height: var(--mmui-row-height);
  width: 100%;
  min-width: 0;
  overflow-x: hidden;
}

.monitor-page :deep(.ant-row),
.monitor-page :deep(.ant-col) {
  min-width: 0;
  max-width: 100%;
}

.monitor-page__header-shell {
  margin: 8px 8px 18px;
}

.monitor-page__header {
  display: flex;
  align-items: center;
  gap: 12px;
  min-height: 54px;
}

.monitor-page__title {
  padding-left: 8px;
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-hero-title);
  font-weight: var(--mmui-text-headline-weight);
  line-height: var(--mmui-line-height-page);
}

.monitor-page__summary {
  margin-left: auto;
  min-height: 42px;
  padding: 0 14px;
  border: 1px solid var(--mmui-shell-border);
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.02);
}

.monitor-page__summary-label,
.monitor-page__summary-hint {
  color: var(--mmui-text-soft);
  font-size: var(--mmui-font-size-footnote);
  line-height: var(--mmui-line-height-footnote);
}

.monitor-page__summary-hint {
  color: var(--mmui-text-muted);
}

.monitor-page__summary-value {
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-size-title);
  font-weight: var(--mmui-text-headline-weight);
  line-height: var(--mmui-line-height-headline);
}

.monitor-page__summary-help {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 32px;
  min-width: 32px;
  height: 32px;
  padding: 0;
  line-height: 1 !important;
  color: var(--mmui-text-muted) !important;
}

.monitor-page__summary-help :deep(.anticon) {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  line-height: 1;
}

.monitor-page__notice.ant-alert {
  margin: 0 8px 16px;
  padding: 12px;
  border-radius: 2px;
  font-size: var(--mmui-font-size-footnote);
  line-height: var(--mmui-line-height-footnote);
}

.monitor-page__aurora-grid {
  display: grid;
  grid-template-columns: repeat(24, minmax(0, 1fr));
  gap: var(--monitor-page-gap);
  box-sizing: border-box;
  width: 100%;
  max-width: 100%;
  min-width: 0;
  margin: 0 8px 12px;
}

.monitor-page__remote-panel,
.monitor-page__chart-card {
  box-sizing: border-box;
  max-width: 100%;
  min-width: 0;
  min-height: 304px;
  overflow: hidden;
  border: 0;
  border-radius: 10px;
  background: var(--mmui-card-surface);
}

.monitor-page__remote-panel {
  grid-column: span 16;
  position: relative;
  padding: var(--monitor-card-padding);
}

.monitor-page__chart-card {
  grid-column: span 8;
  display: flex;
  flex-direction: column;
  width: 100%;
  --monitor-chart-x-padding: var(--monitor-card-padding);
}

.monitor-page__panel-title {
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-size-title);
  font-weight: var(--mmui-text-headline-weight);
  line-height: var(--mmui-line-height-headline);
}

.monitor-page__remote-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 248px;
  gap: var(--monitor-card-padding);
  align-items: center;
  min-width: 0;
  margin-top: var(--monitor-page-gap);
}

.monitor-page__remote-list {
  display: grid;
  gap: 0;
  min-width: 0;
  max-width: 520px;
}

.monitor-page__remote-row {
  display: grid;
  grid-template-columns: 96px minmax(0, 1fr);
  align-items: center;
  gap: 16px;
  min-height: var(--monitor-row-height);
}

.monitor-page__remote-row span {
  color: var(--mmui-text-muted);
  font-size: var(--mmui-font-size-footnote);
  line-height: var(--mmui-line-height-footnote);
}

.monitor-page__remote-row strong {
  min-width: 0;
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-size-body);
  font-weight: var(--mmui-text-body-emphasis-weight);
  line-height: var(--mmui-line-height-body);
  word-break: break-word;
  overflow-wrap: anywhere;
}

.monitor-page__remote-row strong.is-mono {
  font-family: var(--mmui-font-family-mono);
}

.monitor-page__remote-status {
  display: inline-flex !important;
  align-items: center;
  gap: 8px;
  width: fit-content;
  color: var(--mmui-text-muted);
  line-height: var(--mmui-line-height-body);
}

.monitor-page__remote-status i {
  width: 8px;
  min-width: 8px;
  height: 8px;
  border-radius: 999px;
  background: currentColor;
}

.monitor-page__remote-status.is-success {
  color: #53d769;
}

.monitor-page__remote-status.is-danger {
  color: #ff6b72;
}

.monitor-page__remote-status.is-warning {
  color: #f6b73c;
}

.monitor-page__remote-gauge {
  display: grid;
  align-content: center;
  justify-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
  height: 100%;
  min-height: 180px;
  padding-top: 0;
}

.monitor-page__gauge-stage {
  position: relative;
  width: clamp(224px, 22vw, 248px);
  max-width: 100%;
  aspect-ratio: 220 / 156;
  height: auto;
}

.monitor-page__gauge-stage svg {
  display: block;
  width: 100%;
  height: 100%;
  overflow: visible;
}

.monitor-page__gauge-track,
.monitor-page__gauge-progress {
  fill: none;
  stroke-width: 18;
  stroke-linecap: round;
}

.monitor-page__gauge-track {
  stroke: color-mix(in srgb, var(--mmui-shell-border) 58%, transparent);
}

.monitor-page__gauge-progress {
  stroke: var(--gauge-color);
  filter: drop-shadow(0 0 10px color-mix(in srgb, var(--gauge-color) 30%, transparent));
}

.monitor-page__gauge-score {
  fill: var(--mmui-card-title);
  font-size: var(--mmui-font-size-page);
  font-weight: var(--mmui-text-headline-weight);
  dominant-baseline: middle;
}

.monitor-page__gauge-copy {
  position: absolute;
  left: 0;
  right: 0;
  top: 67%;
  display: inline-flex;
  align-items: baseline;
  justify-content: center;
  gap: 6px;
  text-align: center;
  white-space: nowrap;
}

.monitor-page__gauge-copy strong {
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-size-title);
  font-weight: var(--mmui-text-headline-weight);
  line-height: var(--mmui-line-height-headline);
}

.monitor-page__gauge-copy span {
  color: var(--mmui-text-soft);
  font-size: var(--mmui-font-size-footnote);
  line-height: var(--mmui-line-height-footnote);
}

.monitor-page__chart-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: var(--monitor-card-head-height);
  padding: 0 var(--monitor-chart-x-padding);
  background: transparent;
}

.monitor-page__chart-title {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-size-title);
  font-weight: var(--mmui-text-body-emphasis-weight);
  line-height: var(--mmui-line-height-headline);
}

.monitor-page__chart-icon {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  flex: 0 0 36px;
  height: 36px;
  min-width: 36px;
  max-width: 36px;
  min-height: 36px;
  max-height: 36px;
  border-radius: 0;
  background: transparent;
  box-shadow: none;
}

.monitor-page__chart-icon img {
  display: block;
  width: 32px;
  min-width: 32px;
  max-width: 32px;
  height: 32px;
  min-height: 32px;
  max-height: 32px;
  object-fit: contain;
  flex: 0 0 32px;
}

.monitor-page__chart-title span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.monitor-page__chart-unit {
  flex: 0 0 auto;
  color: var(--mmui-text-muted);
  font-size: var(--mmui-font-size-caption);
  line-height: var(--mmui-line-height-caption);
}

.monitor-page__chart-meta {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  padding: 0 var(--monitor-chart-x-padding) 4px;
}

.monitor-page__chart-meta strong {
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-size-title);
  font-weight: var(--mmui-text-headline-weight);
  line-height: var(--mmui-line-height-headline);
}

.monitor-page__chart-meta span {
  color: var(--mmui-text-soft);
  font-size: var(--mmui-font-size-footnote);
  line-height: var(--mmui-line-height-footnote);
  text-align: right;
}

.monitor-page__chart-canvas {
  flex: 1 1 auto;
  box-sizing: border-box;
  width: auto;
  max-width: 100%;
  min-width: 0;
  height: 212px;
  min-height: 0;
  margin: 0 var(--monitor-chart-x-padding);
  padding: 0 0 var(--monitor-card-padding);
}

@media (max-width: 1180px) {
  .monitor-page__remote-panel {
    grid-column: 1 / -1;
  }

  .monitor-page__chart-card {
    grid-column: span 12;
  }
}

@media (max-width: 1023px) {
  .monitor-page__header-shell {
    margin: 8px 8px 14px;
  }

  .monitor-page__header {
    flex-wrap: wrap;
  }

  .monitor-page__title {
    padding-left: 0;
  }

  .monitor-page__summary {
    margin-left: 0;
    min-height: 38px;
    padding: 0 12px;
  }

  .monitor-page__summary-label,
  .monitor-page__summary-hint {
    white-space: nowrap;
    font-size: var(--mmui-font-size-caption);
  }

  .monitor-page__summary-value {
    font-size: var(--mmui-font-size-title);
  }

  .monitor-page__remote-layout {
    grid-template-columns: minmax(0, 1fr) 224px;
    gap: 18px;
  }

  .monitor-page__remote-gauge {
    width: 100%;
    padding-top: 0;
  }
}

@media (max-width: 720px) {
  .monitor-page__preview {
    padding: var(--monitor-card-padding-sm);
  }

  .monitor-page__header-shell,
  .monitor-page__notice.ant-alert,
  .monitor-page__aurora-grid {
    margin-right: 0;
    margin-left: 0;
  }

  .monitor-page__aurora-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .monitor-page__remote-panel,
  .monitor-page__chart-card {
    grid-column: 1 / -1;
    width: 100%;
  }

  .monitor-page__chart-card {
    --monitor-chart-x-padding: var(--monitor-card-padding-sm);
    min-height: 252px;
  }

  .monitor-page__chart-head {
    min-height: var(--monitor-card-head-height);
  }

  .monitor-page__chart-meta {
    padding-top: 0;
  }

  .monitor-page__chart-canvas {
    height: 168px;
    padding-bottom: var(--monitor-card-padding-sm);
  }

  .monitor-page__remote-panel {
    min-height: 252px;
    padding: var(--monitor-card-padding-sm);
  }

  .monitor-page__remote-layout {
    grid-template-columns: minmax(0, 1fr) clamp(150px, 34vw, 188px);
    gap: 12px;
    margin-top: 12px;
  }

  .monitor-page__remote-gauge {
    min-height: 124px;
  }

  .monitor-page__gauge-stage {
    width: clamp(150px, 34vw, 188px);
  }

  .monitor-page__remote-row {
    grid-template-columns: 78px minmax(0, 1fr);
    gap: 10px;
    min-height: 38px;
  }

  .monitor-page__gauge-copy {
    gap: 4px;
  }

  .monitor-page__gauge-copy strong {
    font-size: var(--mmui-font-size-title);
  }

  .monitor-page__gauge-copy span {
    font-size: var(--mmui-font-size-caption);
  }
}

.mmui-theme-root[data-mmui-theme='dark'] .monitor-page__remote-panel,
.mmui-theme-root[data-mmui-theme='dark'] .monitor-page__chart-card {
  background: var(--mmui-card-surface);
}

.mmui-theme-root[data-mmui-theme='dark'] .monitor-page__chart-head {
  background-image: none;
}

.mmui-theme-root[data-mmui-theme='dark'] .monitor-page__chart-icon {
  background: transparent;
  box-shadow: none;
}

@media (max-width: 420px) {
  .monitor-page__chart-card {
    --monitor-chart-x-padding: var(--monitor-card-padding-sm);
    min-height: 228px;
  }

  .monitor-page__chart-head {
    min-height: 56px;
  }

  .monitor-page__chart-meta {
    padding-top: 0;
  }

  .monitor-page__chart-canvas {
    height: 148px;
    padding-bottom: var(--monitor-card-padding-sm);
  }

  .monitor-page__remote-panel {
    min-height: 226px;
    padding: var(--monitor-card-padding-sm);
  }

  .monitor-page__remote-layout {
    grid-template-columns: minmax(0, 1fr) min(142px, 34vw);
    gap: 8px;
    margin-top: 10px;
  }

  .monitor-page__remote-gauge {
    min-height: 108px;
  }

  .monitor-page__gauge-stage {
    width: min(142px, 34vw);
  }

  .monitor-page__remote-row {
    grid-template-columns: 64px minmax(0, 1fr);
    gap: 8px;
    min-height: 34px;
  }

  .monitor-page__remote-row span,
  .monitor-page__remote-row strong,
  .monitor-page__gauge-copy span {
    font-size: var(--mmui-font-size-caption);
  }

  .monitor-page__gauge-copy strong {
    font-size: var(--mmui-font-size-body);
  }
}
</style>

