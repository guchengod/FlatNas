<script setup lang="ts">
import { ref, onMounted, onUnmounted, computed, watch, nextTick } from "vue";
import { useMainStore } from "@/stores/main";
import type { WidgetConfig } from "@/types";
import { useResumeRefresh } from "@/composables/useResumeRefresh";

type DockerApiState = "disabled" | "unavailable" | "ready";

type DockerPort = {
  PublicPort?: number;
  PrivatePort?: number;
};

type DockerStats = {
  cpuPercent: number;
  memUsage: number;
  memLimit: number;
  memPercent: number;
  netIO?: { rx: number; tx: number };
  blockIO?: { read: number; write: number };
};

type InspectLite = {
  networkMode: string;
  ports: number[];
};

type DockerContainer = {
  Id: string;
  Names: string[];
  Image: string;
  State: string;
  Status: string;
  Ports: DockerPort[];
  hasUpdate?: boolean;
  stats?: DockerStats;
  mockStartAt?: number;
};

interface DockerInfo {
  OSType: string;
  Architecture: string;
  Containers: number;
  Name: string;
  Images: number;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  [key: string]: any;
}

type DockerContainersResponse = {
  success: boolean;
  state?: DockerApiState;
  error?: string;
  data?: DockerContainer[];
  updateStatus?: UpdateCheckStatus;
};

type DockerInfoResponse = {
  success: boolean;
  state?: DockerApiState;
  error?: string;
  info?: DockerInfo;
  version?: { Version?: string };
  socketPath?: string;
};

const store = useMainStore();

// Polling intervals (ms)
const POLL_INTERVAL_MIN = 12000;
const POLL_INTERVAL_MAX = 17000;
const POLL_INTERVAL_ERROR = 36000;

const props = defineProps<{ widget?: WidgetConfig; compact?: boolean; variant?: "panel" | "caps" }>();

const MB = 1024 * 1024;
const dockerInfo = ref<DockerInfo | null>(null);
const unhealthyCount = computed(
  () =>
    containers.value.filter((c) => c.Status && c.Status.toLowerCase().includes("unhealthy")).length,
);

const MOCK_CONTAINERS: DockerContainer[] = [
  ...[
    {
      Id: "mock-1",
      Names: ["/nginx-proxy"],
      Image: "nginx:latest",
      State: "running",
      Status: "Up 2 hours",
      Ports: [{ PublicPort: 80, PrivatePort: 80 }],
      stats: {
        cpuPercent: 0.5,
        memUsage: 50 * 1024 * 1024,
        memLimit: 1024 * 1024 * 1024,
        memPercent: 4.8,
      },
    },
    {
      Id: "mock-2",
      Names: ["/redis-cache"],
      Image: "redis:alpine",
      State: "running",
      Status: "Up 5 days",
      Ports: [{ PublicPort: 6379, PrivatePort: 6379 }],
      stats: {
        cpuPercent: 0.1,
        memUsage: 20 * 1024 * 1024,
        memLimit: 1024 * 1024 * 1024,
        memPercent: 1.9,
      },
    },
    {
      Id: "mock-3",
      Names: ["/postgres-db"],
      Image: "postgres:15",
      State: "running",
      Status: "Up 12 hours",
      Ports: [{ PublicPort: 5432, PrivatePort: 5432 }],
      stats: {
        cpuPercent: 1.2,
        memUsage: 120 * 1024 * 1024,
        memLimit: 2048 * 1024 * 1024,
        memPercent: 5.8,
      },
    },
    {
      Id: "mock-4",
      Names: ["/stopped-service"],
      Image: "busybox:latest",
      State: "exited",
      Status: "Exited (0) 3 hours ago",
      Ports: [],
    },
    {
      Id: "mock-5",
      Names: ["/internal-worker"],
      Image: "python:3.9-slim",
      State: "running",
      Status: "Up 45 mins",
      Ports: [], // No public ports
      stats: {
        cpuPercent: 45.5,
        memUsage: 300 * 1024 * 1024,
        memLimit: 1024 * 1024 * 1024,
        memPercent: 29.3,
      },
    },
    {
      Id: "mock-6",
      Names: ["/very-long-container-name-for-testing-ui-layout-truncation"],
      Image: "node:18-alpine",
      State: "running",
      Status: "Up 1 day",
      Ports: [
        { PublicPort: 3000, PrivatePort: 3000 },
        { PublicPort: 8080, PrivatePort: 8080 },
      ],
      stats: {
        cpuPercent: 2.5,
        memUsage: 150 * 1024 * 1024,
        memLimit: 1024 * 1024 * 1024,
        memPercent: 14.6,
      },
    },
  ],
  ...Array.from({ length: 44 }, (_, i) => ({
    Id: `mock-extra-${i + 7}`,
    Names: [`/extra-container-${i + 7}`],
    Image: "alpine:latest",
    State: Math.random() > 0.2 ? "running" : "exited",
    Status: "Up 1 hour",
    Ports: [{ PublicPort: 9000 + i, PrivatePort: 80 }],
    stats: {
      cpuPercent: +(Math.random() * 5).toFixed(1),
      memUsage: Math.round((20 + Math.random() * 100) * 1024 * 1024),
      memLimit: 1024 * 1024 * 1024,
      memPercent: 5.0,
    },
  })),
];

const useMock = computed(() => Boolean(props.widget?.data?.useMock));
const autoUpdateEnabled = computed(() => Boolean(props.widget?.data?.autoUpdate));
const isDockerFeatureEnabled = computed(() => Boolean(store.systemConfig.enableDocker));
const containers = ref<DockerContainer[]>([]);
const error = ref("");
const dockerState = ref<DockerApiState>(isDockerFeatureEnabled.value ? "unavailable" : "disabled");
let pollTimer: ReturnType<typeof setInterval> | null = null;

const formatDockerError = (msg: string) => {
  if (!msg) return "";
  if (dockerState.value === "disabled") {
    return "Docker 服务已关闭，请在设置中开启“Docker 服务”总开关。";
  }
  const lower = msg.toLowerCase();
  if (lower.includes("docker is disabled")) {
    return "Docker 服务已关闭，请在设置中开启“Docker 服务”总开关。";
  }
  if (lower.includes("docker not available")) {
    return "Docker 未启用或未配置连接地址。容器部署请挂载 /var/run/docker.sock 并设置 dockerHost=unix:///var/run/docker.sock";
  }
  if (lower.includes("docker.sock") || lower.includes("unix:///var/run/docker.sock")) {
    return "无法连接 Docker Socket，请确认宿主机 Docker 已启动，并在容器中挂载 /var/run/docker.sock";
  }
  if (
    lower.includes("pipe/docker_engine") ||
    lower.includes("open //./pipe/docker_engine") ||
    lower.includes("system cannot find the file specified")
  ) {
    return "未检测到 Docker 引擎，请启动 Docker Desktop 或配置 dockerHost";
  }
  if (lower.includes("elevated privileges")) {
    return "Windows 需要管理员权限访问 Docker 引擎";
  }
  return msg;
};

const errorDisplay = computed(() => formatDockerError(error.value));

const formatDuration = (ms: number) => {
  const s = Math.floor(ms / 1000);
  const m = Math.floor(s / 60);
  const h = Math.floor(m / 60);
  const d = Math.floor(h / 24);
  if (d > 0) return `${d} days`;
  if (h > 0) return `${h} hours`;
  if (m > 0) return `${m} mins`;
  return `${s}s`;
};

const formatBytes = (bytes: number) => {
  if (!bytes || bytes <= 0) return "0B";
  const k = 1024;
  const sizes = ["B", "KB", "MB", "GB", "TB"];
  const rawIndex = Math.floor(Math.log(bytes) / Math.log(k));
  const i = Math.min(Math.max(rawIndex, 0), sizes.length - 1);
  return parseFloat((bytes / Math.pow(k, i)).toFixed(1)) + (sizes[i] ?? "B");
};

const performMockAction = (id: string, action: string) => {
  const idx = containers.value.findIndex((c) => c.Id === id);
  if (idx < 0) return;
  const c = containers.value[idx]!;
  if (action === "start") {
    c.State = "running";
    c.mockStartAt = Date.now();
    const memLimit = 1024 * MB;
    const memUsage = Math.round(20 * MB + Math.random() * 80 * MB);
    const cpuPercent = +(Math.random() * 2).toFixed(1);
    const memPercent = +((memUsage / memLimit) * 100).toFixed(1);
    c.stats = { cpuPercent, memUsage, memLimit, memPercent };
    c.Status = `Up ${formatDuration(0)}`;
  } else if (action === "stop") {
    c.State = "exited";
    c.stats = undefined;
    c.Status = "Exited";
  } else if (action === "restart") {
    c.State = "running";
    c.mockStartAt = Date.now();
    const memLimit = 1024 * MB;
    const memUsage = Math.round(20 * MB + Math.random() * 80 * MB);
    const cpuPercent = +(Math.random() * 2).toFixed(1);
    const memPercent = +((memUsage / memLimit) * 100).toFixed(1);
    c.stats = { cpuPercent, memUsage, memLimit, memPercent };
    c.Status = `Up ${formatDuration(0)}`;
  }
  containers.value = [...containers.value];
};

const errorCount = ref(0);
const lastMockUpdate = ref(0);

interface UpdateCheckStatus {
  lastCheck: number;
  isChecking: boolean;
  lastError: string | null;
  checkedCount: number;
  totalCount?: number;
  updateCount: number;
  failures?: { name: string; error: string }[];
}
const updateStatus = ref<UpdateCheckStatus | null>(null);
const isCheckingUpdate = ref(false);

const applyDockerDisabledState = () => {
  dockerState.value = "disabled";
  dockerInfo.value = null;
  updateStatus.value = null;
  containers.value = [];
  errorCount.value = 0;
  error.value = "Docker 服务已关闭";
  stopPolling();
};

const triggerUpdateCheck = async () => {
  if (isCheckingUpdate.value || updateStatus.value?.isChecking) return;
  if (!isDockerFeatureEnabled.value) {
    showToast("请先开启 Docker 服务");
    return;
  }
  if (!autoUpdateEnabled.value) {
    showToast("请先开启自动升级镜像");
    return;
  }
  try {
    isCheckingUpdate.value = true;
    const headers = store.getHeaders();
    await fetch("/api/docker/check-updates", { method: "POST", headers });
    // 立即刷新一次以获取最新状态（变为 isChecking=true）
    setTimeout(fetchContainers, 500);
  } catch (e) {
    console.error("Failed to trigger update check", e);
  } finally {
    isCheckingUpdate.value = false;
  }
};

const isLoading = ref(false);

const fetchContainers = async () => {
  if (!isDockerFeatureEnabled.value) {
    applyDockerDisabledState();
    return;
  }
  if (useMock.value) {
    dockerState.value = "ready";
    if (!containers.value.length) {
      containers.value = JSON.parse(JSON.stringify(MOCK_CONTAINERS)) as DockerContainer[];
      containers.value.forEach((c) => {
        if (c.State === "running") c.mockStartAt = Date.now();
      });
      lastMockUpdate.value = Date.now();
      // 模拟模式下也要触发 prefetch，确保逻辑一致性（虽然 mock 不发请求，但可能涉及状态处理）
      prefetchInspectForContainers(containers.value);
    } else {
      const now = Date.now();
      // Throttle mock updates to match real data frequency (5s)
      if (now - lastMockUpdate.value < 4500) {
        error.value = "";
        return;
      }
      lastMockUpdate.value = now;

      containers.value = containers.value.map((c) => {
        if (c.State === "running") {
          const memLimit = c.stats?.memLimit ?? 1024 * MB;
          const baseMem = c.stats?.memUsage ?? 50 * MB;
          const memUsage = Math.max(
            20 * MB,
            Math.min(memLimit * 0.8, Math.round(baseMem * (1 + (Math.random() - 0.5) * 0.1))),
          );
          const cpuBase = c.stats?.cpuPercent ?? 0.5;
          const cpuPercent = Math.max(
            0,
            Math.min(100, +(cpuBase * (1 + (Math.random() - 0.5) * 0.2)).toFixed(1)),
          );
          const memPercent = +((memUsage / memLimit) * 100).toFixed(1);
          const netIO = c.stats?.netIO || { rx: 0, tx: 0 };
          const blockIO = c.stats?.blockIO || { read: 0, write: 0 };
          // Randomly increase mock stats
          if (Math.random() > 0.5) {
            netIO.rx += Math.floor(Math.random() * 1024 * 10);
            netIO.tx += Math.floor(Math.random() * 1024 * 10);
            blockIO.read += Math.floor(Math.random() * 1024 * 10);
            blockIO.write += Math.floor(Math.random() * 1024 * 10);
          }

          c.stats = { cpuPercent, memUsage, memLimit, memPercent, netIO, blockIO };
          if (c.mockStartAt) c.Status = `Up ${formatDuration(Date.now() - c.mockStartAt)}`;
        }
        return c;
      });
    }
    error.value = "";
    return;
  }
  try {
    isLoading.value = true;
    const headers = store.getHeaders();
    const res = await fetch("/api/docker/containers", { headers });

    if (!res.ok) {
      // 网络请求失败，不停止轮询，只是记录错误
      // 也不清空现有数据，保持显示旧数据
      error.value = "连接异常，正在重试...";
      return;
    }

    const data = (await res.json()) as DockerContainersResponse;
    if (data.success) {
      dockerState.value = data.state || "ready";
      containers.value = (data.data || []) as DockerContainer[];
      if (data.updateStatus) {
        updateStatus.value = data.updateStatus;
      }
      prefetchInspectForContainers(containers.value);
      errorCount.value = 0;
      error.value = "";
    } else {
      if (data.state === "disabled") {
        applyDockerDisabledState();
        return;
      }
      dockerState.value = data.state || "unavailable";
      // 只有明确收到后端说 Docker 不可用时，才清空数据
      if (dockerState.value === "unavailable") {
        // 如果我们之前有数据，尽量保留，除非用户手动刷新或者真的长时间连不上
        // 这里稍微宽容一点：如果之前有数据，不轻易清空，只是标记错误
        // containers.value = []; // 移除这行，尽量保留数据
        error.value = data.error || "Docker 不可用";
        errorCount.value++;

        // 如果 Docker 明确不可用，为了节省资源，直接停止自动轮询
        // 但如果还在启动宽容期内（retryDeadline），则继续尝试
        if (Date.now() < retryDeadline.value) {
          error.value = (data.error || "Docker 不可用") + " (启动检测中...)";
          // 不调用 stopPolling，让 startPolling 继续调度
        } else {
          // 超过宽容期，停止轮询
          // 用户可以通过点击“重试连接”按钮手动重新开始
          stopPolling();
          return;
        }
      } else {
        // 其他业务错误，保留数据，显示错误
        error.value = data.error || "获取数据失败";
      }
    }
  } catch (e: unknown) {
    // 网络层错误（如断网、超时），保留数据，不停止轮询
    // containers.value = []; // 保持旧数据
    const msg = e instanceof Error ? e.message : String(e);
    error.value = "网络连接不稳定: " + msg;
    // 不停止轮询，内网穿透环境下允许失败
  } finally {
    isLoading.value = false;
  }
};

const toastMessage = ref("");
let toastTimer: ReturnType<typeof setTimeout> | null = null;

const showToast = (msg: string, duration = 2000) => {
  toastMessage.value = msg;
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    toastMessage.value = "";
    toastTimer = null;
  }, duration);
};

const fetchDockerInfo = async (silent = true) => {
  if (!isDockerFeatureEnabled.value) {
    applyDockerDisabledState();
    if (!silent) {
      showToast("Docker 服务已关闭");
    }
    return;
  }
  if (useMock.value) return;
  try {
    const headers = store.getHeaders();
    const res = await fetch("/api/docker/info", { headers });
    const data = (await res.json()) as DockerInfoResponse;
    if (data.success && data.state === "ready") {
      dockerState.value = "ready";
      dockerInfo.value = data.info;
      if (!silent) {
        showToast("✅ Docker 连接成功");
      }
    } else {
      dockerState.value = data.state || "unavailable";
      if (data.state === "disabled") {
        applyDockerDisabledState();
        if (!silent) showToast("Docker 服务已关闭");
        return;
      }
      if (!silent) showToast(`❌ 连接失败: ${data.error}`);
    }
  } catch (e: unknown) {
    if (!silent) {
      const msg = e instanceof Error ? e.message : String(e);
      showToast("❌ 网络错误: " + msg);
    }
  }
};

const retryDeadline = ref(0);
const RETRY_WINDOW = 3 * 60 * 1000; // 3分钟
const RETRY_INTERVAL = 10000; // 10秒

const checkConnection = (silent = false) => {
  if (!isDockerFeatureEnabled.value) {
    applyDockerDisabledState();
    return;
  }
  error.value = "";
  errorCount.value = 0;
  retryDeadline.value = Date.now() + RETRY_WINDOW; // 重置重试窗口
  fetchContainers();
  fetchDockerInfo(silent);
  startPolling();
};

const handleAction = async (id: string, action: string) => {
  if (!isDockerFeatureEnabled.value) {
    showToast("Docker 服务已关闭");
    return;
  }
  if (useMock.value) {
    performMockAction(id, action);
    return;
  }
  try {
    const headers = store.getHeaders();
    const res = await fetch(`/api/docker/container/${id}/${action}`, {
      method: "POST",
      headers,
    });
    if (res.ok) fetchContainers();
  } catch (e) {
    console.error(e);
  }
};

const startPolling = () => {
  if (!isDockerFeatureEnabled.value) return;
  if (pollTimer) clearTimeout(pollTimer);

  const poll = async () => {
    if (document.visibilityState === "hidden") return;

    // 如果之前被标记停止，这里可以根据需求决定是否继续
    // 但根据最新需求，我们尽量不停止，而是降频

    await fetchContainers();
    cleanupCache();

    // 动态频率算法：
    // 1. 错误状态：
    //    a. 启动宽容期内：10秒 (RETRY_INTERVAL)
    //    b. 超过宽容期：30秒 (降频避险)
    // 2. 正常状态：12-17秒随机
    let interval = POLL_INTERVAL_MIN + Math.random() * (POLL_INTERVAL_MAX - POLL_INTERVAL_MIN);

    if (useMock.value) {
      interval = 5000;
    } else if (errorCount.value > 0) {
      if (Date.now() < retryDeadline.value) {
        interval = RETRY_INTERVAL;
      } else {
        interval = POLL_INTERVAL_ERROR;
      }
    }

    // 重新调度下一次轮询
    // 注意：这里必须重新赋值 pollTimer，否则 stopPolling 无法清除新的定时器
    pollTimer = setTimeout(poll, interval);
  };

  // 首次启动给一个 0~2秒 的随机延迟，避免多个组件同时请求
  const initialDelay = Math.random() * 2000;
  pollTimer = setTimeout(poll, initialDelay);
};

const stopPolling = () => {
  if (pollTimer) clearTimeout(pollTimer);
  pollTimer = null;
};

useResumeRefresh({
  onHidden: () => {
    stopPolling();
  },
  onVisible: () => {
    if (isDockerFeatureEnabled.value) checkConnection(true);
  },
  onOnline: () => {
    if (isDockerFeatureEnabled.value) checkConnection(true);
  },
});

const closeMenusOnOutside = (event: MouseEvent) => {
  if (!(event.target as HTMLElement)?.closest(".docker-more-wrap")) openMenuId.value = null;
};

onMounted(() => {
  if (isDockerFeatureEnabled.value) {
    // 恢复自动加载，确保添加到桌面后能自动显示内容
    checkConnection();
  } else {
    applyDockerDisabledState();
  }
  document.addEventListener("click", closeMenusOnOutside);
});

onUnmounted(() => {
  stopPolling();
  document.removeEventListener("click", closeMenusOnOutside);
});

watch(
  () => store.systemConfig.enableDocker,
  (enabled) => {
    if (enabled) {
      dockerState.value = "unavailable";
      error.value = "";
      checkConnection(true);
    } else {
      applyDockerDisabledState();
    }
  },
);

const inspectCache = ref<Record<string, { ts: number; data: InspectLite }>>({});
const INSPECT_TTL = 60_000;
const inflightInspect = new Set<string>();

const cleanupCache = () => {
  const now = Date.now();
  for (const key in inspectCache.value) {
    const entry = inspectCache.value[key];
    if (entry && now - entry.ts > INSPECT_TTL) {
      delete inspectCache.value[key];
    }
  }
};

const normalizeContainerName = (s: string) =>
  String(s || "")
    .replace(/^\//, "")
    .trim();

const fetchInspectLite = async (id: string): Promise<InspectLite | null> => {
  if (!isDockerFeatureEnabled.value) return null;
  const cached = inspectCache.value[id];
  const now = Date.now();
  if (cached && now - cached.ts < INSPECT_TTL) return cached.data;
  if (inflightInspect.has(id)) return cached ? cached.data : null;
  inflightInspect.add(id);
  try {
    const headers = store.getHeaders();
    const res = await fetch(`/api/docker/container/${encodeURIComponent(id)}/inspect-lite`, {
      headers,
    });
    const payload = await res.json().catch(() => ({}));
    if (!res.ok || !payload || !payload.success) return cached ? cached.data : null;
    const data = payload.data as InspectLite;
    if (!data || typeof data.networkMode !== "string" || !Array.isArray(data.ports)) {
      return cached ? cached.data : null;
    }
    inspectCache.value = { ...inspectCache.value, [id]: { ts: now, data } };
    return data;
  } catch {
    return cached ? cached.data : null;
  } finally {
    inflightInspect.delete(id);
  }
};

const getPublishedPorts = (c: DockerContainer): number[] =>
  (c.Ports || [])
    .map((p) => p.PublicPort)
    .filter((x): x is number => typeof x === "number" && Number.isFinite(x) && x > 0 && x <= 65535);

const getDetectedPorts = (c: DockerContainer): number[] => {
  const published = getPublishedPorts(c);
  if (published.length > 0) return published;
  const cached = inspectCache.value[c.Id]?.data;
  if (!cached) return [];
  if (cached.networkMode !== "host") return [];
  return (cached.ports || []).filter(
    (p) => typeof p === "number" && Number.isFinite(p) && p > 0 && p <= 65535,
  );
};

// 常见 Web 端口优先级列表
const PREFERRED_PRIVATE_PORTS = [
  80, 443, 8080, 8000, 8096, 3000, 5000, 5001, 5244, 5678, 9000, 9091,
];

const getPreferredPort = (c: DockerContainer): number | null => {
  // 1. 尝试从 Ports 映射中找到 PrivatePort 匹配的
  if (c.Ports && c.Ports.length > 0) {
    // 优先找 PrivatePort 在列表中的
    // 排序：优先列表中的 index 小的优先
    const sorted = [...c.Ports].sort((a, b) => {
      const idxA = a.PrivatePort ? PREFERRED_PRIVATE_PORTS.indexOf(a.PrivatePort) : -1;
      const idxB = b.PrivatePort ? PREFERRED_PRIVATE_PORTS.indexOf(b.PrivatePort) : -1;
      // 如果都在列表中，按列表顺序
      if (idxA !== -1 && idxB !== -1) return idxA - idxB;
      // 如果有一个在列表中，它优先
      if (idxA !== -1) return -1;
      if (idxB !== -1) return 1;
      // 都不在列表中，保持原样 (或者按 PublicPort 排序?)
      return 0;
    });

    const best = sorted.find(
      (p) => typeof p.PublicPort === "number" && p.PublicPort > 0 && p.PublicPort <= 65535,
    );
    if (best) return best.PublicPort!;
  }

  // 2. 如果没有 Ports (Host模式)，尝试从 inspectCache 获取
  const cached = inspectCache.value[c.Id]?.data;
  if (cached && cached.ports && cached.ports.length > 0) {
    const validPorts = cached.ports.filter(
      (p) => typeof p === "number" && Number.isFinite(p) && p > 0 && p <= 65535,
    );
    if (validPorts.length > 0) {
      // 同样尝试匹配优先级
      const sorted = validPorts.sort((a, b) => {
        const idxA = PREFERRED_PRIVATE_PORTS.indexOf(a);
        const idxB = PREFERRED_PRIVATE_PORTS.indexOf(b);
        if (idxA !== -1 && idxB !== -1) return idxA - idxB;
        if (idxA !== -1) return -1;
        if (idxB !== -1) return 1;
        return 0;
      });
      return sorted[0] ?? null;
    }
  }

  // 3. 最后尝试使用 PrivatePort
  // 有些容器只有 PrivatePort 没有 PublicPort (如 bridge 模式未映射)，
  // 但用户可能通过内网路由访问
  if (c.Ports && c.Ports.length > 0) {
    const sorted = [...c.Ports]
      .filter((p) => p.PrivatePort)
      .sort((a, b) => {
        const idxA = a.PrivatePort ? PREFERRED_PRIVATE_PORTS.indexOf(a.PrivatePort) : -1;
        const idxB = b.PrivatePort ? PREFERRED_PRIVATE_PORTS.indexOf(b.PrivatePort) : -1;
        if (idxA !== -1 && idxB !== -1) return idxA - idxB;
        if (idxA !== -1) return -1;
        if (idxB !== -1) return 1;
        return 0;
      });

    const first = sorted[0];
    if (first?.PrivatePort) return first.PrivatePort;
  }

  return null;
};

const prefetchInspectForContainers = (list: DockerContainer[]) => {
  if (useMock.value || !isDockerFeatureEnabled.value) return;

  // Cleanup cache: remove entries for containers that no longer exist
  const currentIds = new Set(list.map((c) => c.Id));
  const newCache = { ...inspectCache.value };
  let changed = false;
  for (const id in newCache) {
    if (!currentIds.has(id)) {
      delete newCache[id];
      changed = true;
    }
  }
  if (changed) {
    inspectCache.value = newCache;
  }

  // 找出需要 Inspect 的容器（没有 PublicPort 的容器）
  const targets = list.filter((c) => c && c.Id && getPublishedPorts(c).length === 0);

  // 批量处理策略：每 5 个一组，每组之间增加随机延迟
  // 避免一次性发起几十个请求导致浏览器或后端拥堵
  const CHUNK_SIZE = 5;

  for (let i = 0; i < targets.length; i += CHUNK_SIZE) {
    const chunk = targets.slice(i, i + CHUNK_SIZE);

    // 计算延迟：
    // 基础延迟：每组间隔 1000ms
    // 随机抖动：0~500ms
    // 第一组延迟很短，后续组逐渐推后
    const delay = i * 200 + Math.random() * 500;

    setTimeout(() => {
      chunk.forEach((c) => {
        void fetchInspectLite(c.Id);
      });
    }, delay);
  }
};

const cleanHost = (host: string) => {
  return host
    .replace(/^https?:\/\//i, "") // 移除协议头
    .replace(/\/+$/, "") // 移除尾部斜杠
    .trim();
};

const getContainerLanUrl = (c: DockerContainer): string => {
  const port = getPreferredPort(c);
  if (!port) return "";
  const lanHost =
    (props.widget?.data && typeof props.widget.data.lanHost === "string"
      ? props.widget.data.lanHost.trim()
      : "") || "";

  const host = cleanHost(lanHost) || window.location.hostname;
  const scheme = port === 443 ? "https" : "http";
  return `${scheme}://${host}:${port}`;
};

const getContainerPublicUrl = (c: DockerContainer): string => {
  const port = getPreferredPort(c);
  if (!port) return "";

  const map =
    (props.widget?.data &&
    typeof (props.widget.data as Record<string, unknown>).publicHosts === "object"
      ? ((props.widget!.data as Record<string, unknown>).publicHosts as Record<string, string>)
      : {}) || {};
  const mapped = map[c.Id]?.trim() || "";
  const globalPublic =
    (props.widget?.data && typeof props.widget.data.publicHost === "string"
      ? props.widget.data.publicHost.trim()
      : "") || "";

  // 1. 如果有单独映射的地址
  if (mapped) {
    // 如果 mapped 看起来像完整的 URL (包含协议或端口)，直接使用
    if (/^https?:\/\//i.test(mapped)) return mapped;
    // 否则假设是 hostname，拼接协议和端口
    const scheme = port === 443 ? "https" : "http";
    return `${scheme}://${cleanHost(mapped)}:${port}`;
  }

  // 2. 如果有全局公网 Host
  if (globalPublic) {
    const scheme = port === 443 ? "https" : "http";
    return `${scheme}://${cleanHost(globalPublic)}:${port}`;
  }

  // 3. 默认回退到当前 Host
  const host = window.location.hostname;
  const scheme = port === 443 ? "https" : "http";
  return `${scheme}://${host}:${port}`;
};

const getDisabledContainers = () => {
  if (!props.widget || !props.widget.data) return [];
  return (props.widget.data.disabledContainers as string[]) || [];
};

const isAutoUpdateDisabled = (id: string) => {
  const list = getDisabledContainers();
  return list.includes(id);
};

const toggleAutoUpdateDisabled = (id: string, disabled: boolean) => {
  if (!props.widget) return;

  const widgetInStore = store.widgets.find((w) => w.id === props.widget!.id);
  if (!widgetInStore) return;

  if (!widgetInStore.data) widgetInStore.data = {};

  const list = new Set(getDisabledContainers());
  if (disabled) {
    list.add(id);
  } else {
    list.delete(id);
  }

  widgetInStore.data.disabledContainers = Array.from(list);
  store.markDirty();

  showToast(disabled ? "已禁止该容器自动升级" : "已恢复该容器自动升级");
};

const openContainerUrl = (c: DockerContainer) => {
  const url = getContainerLanUrl(c);
  if (url) window.open(url, "_blank");
};

const openContainerPublicUrl = (c: DockerContainer) => {
  const url = getContainerPublicUrl(c);
  if (url) window.open(url, "_blank");
};

const addToHome = (c: DockerContainer) => {
  // 1. Find or create "Docker" group
  let dockerGroup = store.groups.find((g) => g.title === "Docker");
  if (!dockerGroup) {
    const newGroupId = Date.now().toString();
    store.groups.push({
      id: newGroupId,
      title: "Docker",
      items: [],
      // Default settings for Docker group
      cardLayout: "horizontal",
      gridGap: 8,
      cardSize: 120,
      iconSize: 48,
      showCardBackground: true,
    });
    dockerGroup = store.groups.find((g) => g.title === "Docker");
  }

  if (!dockerGroup) return; // Should not happen

  const addImpl = async () => {
    let lanUrl = getContainerLanUrl(c);
    let publicUrl = getContainerPublicUrl(c);

    if (!lanUrl && !publicUrl) {
      await fetchInspectLite(c.Id);
      lanUrl = getContainerLanUrl(c);
      publicUrl = getContainerPublicUrl(c);
    }

    if (!lanUrl && !publicUrl) {
      const port = prompt("未检测到端口映射/暴露端口，请手动输入端口号 (例如 8080):")?.trim();
      if (!port) return;
      const portNum = parseInt(port, 10);
      if (!Number.isFinite(portNum) || portNum <= 0 || portNum > 65535) return;
      const lanHost =
        (props.widget?.data && typeof props.widget.data.lanHost === "string"
          ? props.widget.data.lanHost.trim()
          : "") || "";
      const host = lanHost || window.location.hostname;
      lanUrl = `http://${host}:${portNum}`;
      publicUrl = `http://${window.location.hostname}:${portNum}`;
    }

    const title = normalizeContainerName(c.Names?.[0] || "Container");

    const exists = dockerGroup.items.some((item) => {
      if (item.containerId && item.containerId === c.Id) return true;
      const n = normalizeContainerName(item.containerName || "");
      if (n && n === title) return true;
      return false;
    });
    if (exists) {
      showToast(`容器 "${title}" 已存在`);
      return;
    }

    const newItem = {
      id: Date.now().toString(),
      title: title,
      url: publicUrl,
      lanUrl: lanUrl,
      icon: "", // We can try to fetch icon later or let user set it
      isPublic: false,
      openInNewTab: true,
      containerId: c.Id,
      containerName: title,
      allowRestart: true,
      allowStop: true,
      description: "Docker Container", // Optional description
    };

    store.addItem(newItem, dockerGroup.id);
    store.markDirty();
    void store.saveData(true);
    showToast(`已添加 "${title}"`);
  };

  void addImpl();
};

const editingPublicId = ref<string | null>(null);
const publicHostTemp = ref("");
const promptPublicHost = (c: DockerContainer) => {
  const map =
    (props.widget?.data &&
    typeof (props.widget.data as Record<string, unknown>).publicHosts === "object"
      ? ((props.widget!.data as Record<string, unknown>).publicHosts as Record<string, string>)
      : {}) || {};
  publicHostTemp.value = map[c.Id] || "";
  editingPublicId.value = c.Id;
};
const savePublicHost = (c: DockerContainer) => {
  const w = store.widgets.find((x) => x.id === props.widget?.id);
  if (!w) return;
  if (!w.data) w.data = {};
  const map =
    typeof (w.data as Record<string, unknown>).publicHosts === "object"
      ? ((w.data as Record<string, unknown>).publicHosts as Record<string, string>)
      : {};
  map[c.Id] = publicHostTemp.value.trim();
  (w.data as Record<string, unknown>).publicHosts = map;
  store.markDirty();
  editingPublicId.value = null;
};
const cancelPublicHost = () => {
  editingPublicId.value = null;
};


const runningCount = computed(() => containers.value.filter((c) => c.State === "running").length);
const attentionCount = computed(
  () =>
    containers.value.filter(
      (c) => (c.Status || "").toLowerCase().includes("unhealthy") || c.hasUpdate,
    ).length,
);
const containerFilter = ref<"all" | "running" | "stopped" | "attention">("all");
const containerQuery = ref("");
const openMenuId = ref<string | null>(null);

const containerFilterKey = (c: DockerContainer): "running" | "stopped" | "attention" => {
  if ((c.Status || "").toLowerCase().includes("unhealthy") || c.hasUpdate) return "attention";
  return c.State === "running" ? "running" : "stopped";
};

const visibleContainers = computed(() => {
  const query = containerQuery.value.trim().toLowerCase();
  return containers.value.filter((c) => {
    const filterOk = containerFilter.value === "all" || containerFilterKey(c) === containerFilter.value;
    if (!filterOk) return false;
    if (!query) return true;
    const haystack = [
      normalizeContainerName(c.Names?.[0] || ""),
      c.Image || "",
      c.State || "",
      c.Status || "",
      ...(c.Ports || []).map((p) => `${p.PublicPort ?? ""} ${p.PrivatePort ?? ""}`),
    ]
      .join(" ")
      .toLowerCase();
    return haystack.includes(query);
  });
});

const containerTone = (c: DockerContainer): "ok" | "stopped" | "attention" => {
  if ((c.Status || "").toLowerCase().includes("unhealthy")) return "attention";
  if (c.hasUpdate) return "attention";
  return c.State === "running" ? "ok" : "stopped";
};

const containerStatusLabel = (c: DockerContainer) => {
  if ((c.Status || "").toLowerCase().includes("unhealthy")) return "需关注";
  if (c.hasUpdate) return "有新镜像";
  return c.State === "running" ? "运行中" : "已停止";
};

const portSummary = (c: DockerContainer) => {
  const ports = (c.Ports || [])
    .filter((p) => typeof p.PublicPort === "number" || typeof p.PrivatePort === "number")
    .map((p) => `${p.PublicPort ?? p.PrivatePort} → ${p.PrivatePort ?? p.PublicPort}`);
  if (!ports.length) return "无对外端口";
  return ports.slice(0, 2).join(" · ") + (ports.length > 2 ? ` · +${ports.length - 2}` : "");
};

const memoryText = (c: DockerContainer) =>
  c.stats ? `${Math.round(c.stats.memUsage / MB)} / ${Math.round(c.stats.memLimit / MB)} MB` : "无数据";

const primaryActionLabel = (c: DockerContainer) => {
  if (c.State !== "running") return "启动";
  return c.hasUpdate ? "查更新" : "打开";
};

const closeMenu = () => {
  openMenuId.value = null;
};

const toggleMenu = (id: string) => {
  openMenuId.value = openMenuId.value === id ? null : id;
};

const filterName = computed(() => `docker-filter-${props.widget?.id || "default"}`);

const runPrimaryAction = (c: DockerContainer) => {
  if (c.State !== "running") {
    handleAction(c.Id, "start");
    return;
  }
  if (c.hasUpdate) {
    triggerUpdateCheck();
    return;
  }
  openContainerUrl(c);
};
/* ---------- 胶囊形态（桌面网格） ---------- */
const isCapsVariant = computed(() => props.variant === "caps");
const capsRoot = ref<HTMLElement | null>(null);
const capsBox = ref({ w: 0, h: 0 });
let capsObserver: ResizeObserver | null = null;

const capsNarrow = computed(() => capsBox.value.w > 0 && capsBox.value.w < 180);
const capsShowHeader = computed(() => !capsNarrow.value);
const capsShowMetrics = computed(() => !capsNarrow.value && capsBox.value.w >= 200);

type CapsTierId = "l" | "m" | "s";
type CapsSortKey = "state" | "cpu" | "mem" | "name";
type CapsSortDir = "asc" | "desc";

interface CapsTier {
  id: CapsTierId;
  cap: number;
  gap: number;
  head: number;
  foot: number;
}

const CAPS_TIERS: CapsTier[] = [
  { id: "l", cap: 30, gap: 2, head: 22, foot: 0 },
  { id: "m", cap: 26, gap: 2, head: 20, foot: 0 },
  { id: "s", cap: 22, gap: 1, head: 18, foot: 0 },
];

const CAPS_MAX_ROWS = 7;
const capsTierInfo = computed(() => {
  const h = capsBox.value.h;
  if (h <= 0) return { tier: CAPS_TIERS[0]!, rows: 6 };
  let best = CAPS_TIERS[0]!;
  let bestRows = 0;
  for (const tier of CAPS_TIERS) {
    const avail = h - tier.head - tier.foot;
    const rows = Math.min(
      CAPS_MAX_ROWS,
      Math.max(1, Math.floor((avail + tier.gap) / (tier.cap + tier.gap))),
    );
    if (rows > bestRows) {
      best = tier;
      bestRows = rows;
    }
  }
  return { tier: best, rows: bestRows };
});
const capsTier = computed(() => capsTierInfo.value.tier.id);
const capsShowImage = computed(
  () => capsShowMetrics.value && capsTier.value !== "s" && capsBox.value.w >= 380,
);
const capsShowActions = computed(() => capsShowImage.value);
const capsPerPage = computed(() => {
  if (capsNarrow.value) return 1;
  return Math.max(1, Math.min(12, capsTierInfo.value.rows));
});

const capsSort = ref<{ key: CapsSortKey; dir: CapsSortDir }>({ key: "state", dir: "asc" });
const capsSortActive = computed(() => capsSort.value.key !== "state");
const capsSortLabel = computed(() => {
  const { key, dir } = capsSort.value;
  if (key === "state") return "状态";
  if (key === "name") return "名称";
  const base = key === "cpu" ? "CPU" : "内存";
  return `${base} ${dir === "asc" ? "升序" : "降序"}`;
});

const capsWeight = (c: DockerContainer) => {
  const tone = containerTone(c);
  return tone === "ok" ? 0 : tone === "attention" ? 1 : 2;
};
const capsMetric = (c: DockerContainer, key: "cpu" | "mem") =>
  key === "cpu" ? (c.stats?.cpuPercent ?? -1) : (c.stats?.memUsage ?? -1);

const capsSorted = computed(() => {
  const list = [...visibleContainers.value];
  const { key, dir } = capsSort.value;
  const mul = dir === "asc" ? 1 : -1;
  list.sort((a, b) => {
    if (key === "state") return capsWeight(a) - capsWeight(b);
    if (key === "name") return (a.Names?.[0] ?? "").localeCompare(b.Names?.[0] ?? "") * mul;
    const av = capsMetric(a, key);
    const bv = capsMetric(b, key);
    if (av < 0 && bv < 0) return 0;
    if (av < 0) return 1;
    if (bv < 0) return -1;
    return (av - bv) * mul;
  });
  return list;
});
const capsPageCount = computed(() =>
  Math.max(1, Math.ceil(capsSorted.value.length / capsPerPage.value)),
);
const capsPage = ref(0);
const capsPageItems = computed(() => {
  const start = capsPage.value * capsPerPage.value;
  return capsSorted.value.slice(start, start + capsPerPage.value);
});

const clampCapsPage = () => {
  const max = capsPageCount.value - 1;
  if (capsPage.value > max) capsPage.value = max;
  else if (capsPage.value < 0) capsPage.value = 0;
};
const capsPrev = () => {
  if (capsPage.value > 0) capsPage.value -= 1;
};
const capsNext = () => {
  if (capsPage.value < capsPageCount.value - 1) capsPage.value += 1;
};

const capsSortBtn = ref<HTMLButtonElement | null>(null);
const capsMenuRef = ref<HTMLElement | null>(null);
const capsMenuOpen = ref(false);
const capsMenuStyle = ref<Record<string, string>>({ top: "0px", left: "0px" });

const placeCapsMenu = () => {
  const btn = capsSortBtn.value;
  const menu = capsMenuRef.value;
  if (!btn || !menu) return;
  const rect = btn.getBoundingClientRect();
  const width = menu.offsetWidth || 128;
  const height = menu.offsetHeight || 104;
  const gap = 6;
  const openUp = rect.bottom + gap + height > window.innerHeight - 8;
  const top = openUp ? rect.top - gap - height : rect.bottom + gap;
  const left = Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8));
  capsMenuStyle.value = { top: `${Math.max(8, top)}px`, left: `${left}px` };
};
const openCapsMenu = () => {
  capsMenuOpen.value = true;
  void nextTick(placeCapsMenu);
};
const closeCapsMenu = () => {
  capsMenuOpen.value = false;
};
const toggleCapsMenu = () => {
  if (capsMenuOpen.value) closeCapsMenu();
  else openCapsMenu();
};
const capsMenuDir = (key: "cpu" | "mem") =>
  capsSort.value.key === key && capsSort.value.dir === "asc" ? "升序" : "降序";
const setCapsSort = (key: CapsSortKey) => {
  const cur = capsSort.value;
  if (key === cur.key && key !== "state") {
    capsSort.value = { key, dir: cur.dir === "desc" ? "asc" : "desc" };
  } else {
    capsSort.value = { key, dir: key === "name" ? "asc" : "desc" };
  }
  capsPage.value = 0;
  closeCapsMenu();
};
const onCapsMenuKeydown = (e: KeyboardEvent) => {
  if (e.key === "Escape") {
    closeCapsMenu();
    capsSortBtn.value?.focus();
  }
};
const onCapsDocPointerDown = (e: PointerEvent) => {
  if (!capsMenuOpen.value) return;
  const target = e.target as Node | null;
  if (
    target &&
    (capsMenuRef.value?.contains(target) || capsSortBtn.value?.contains(target))
  )
    return;
  closeCapsMenu();
};
const onCapsViewportChange = () => {
  if (capsMenuOpen.value) closeCapsMenu();
};

let capsSwipeStart: { x: number; y: number } | null = null;
const onCapsPointerDown = (e: PointerEvent) => {
  capsSwipeStart = { x: e.clientX, y: e.clientY };
};
const onCapsPointerUp = (e: PointerEvent) => {
  if (!capsSwipeStart) return;
  const dx = e.clientX - capsSwipeStart.x;
  const dy = e.clientY - capsSwipeStart.y;
  capsSwipeStart = null;
  if (Math.abs(dx) < 40 || Math.abs(dx) < Math.abs(dy)) return;
  if (dx < 0) capsNext();
  else capsPrev();
};
const onCapsKeydown = (e: KeyboardEvent) => {
  if (e.key === "ArrowLeft") {
    e.preventDefault();
    capsPrev();
  } else if (e.key === "ArrowRight") {
    e.preventDefault();
    capsNext();
  } else if (e.key === "Escape") {
    capsPage.value = 0;
  }
};
const onCapsuleActivate = (c: DockerContainer) => {
  if (capsNarrow.value) {
    capsNext();
    return;
  }
  runPrimaryAction(c);
};
const capsRestart = (c: DockerContainer) => {
  void handleAction(c.Id, "restart");
};
const capsCpuText = (c: DockerContainer) =>
  c.stats ? `${c.stats.cpuPercent.toFixed(1)}%` : c.State === "running" ? "--" : "停止";
const capsMemText = (c: DockerContainer) =>
  c.stats ? `${Math.round(c.stats.memUsage / MB)}M` : c.State === "running" ? "--" : "0M";

watch(capsPageCount, clampCapsPage);
watch(capsPerPage, clampCapsPage);
watch([containerFilter, containerQuery], () => {
  capsPage.value = 0;
});
watch(capsPage, (value) => {
  const data = props.widget?.data as Record<string, unknown> | undefined;
  if (data) data.dockerPage = value;
});
watch(
  capsSort,
  (value) => {
    const data = props.widget?.data as Record<string, unknown> | undefined;
    if (data) data.dockerSort = { ...value };
  },
  { deep: true },
);

onMounted(() => {
  const savedPage = Number(props.widget?.data?.dockerPage);
  if (Number.isFinite(savedPage) && savedPage > 0) capsPage.value = savedPage;
  const savedSort = props.widget?.data?.dockerSort as
    | { key?: string; dir?: string }
    | undefined;
  if (savedSort && ["state", "cpu", "mem", "name"].includes(String(savedSort.key))) {
    capsSort.value = {
      key: savedSort.key as CapsSortKey,
      dir: savedSort.dir === "asc" ? "asc" : "desc",
    };
  }
  const el = capsRoot.value;
  if (el && typeof ResizeObserver !== "undefined") {
    capsObserver = new ResizeObserver((entries) => {
      const entry = entries[0];
      if (!entry) return;
      capsBox.value = { w: entry.contentRect.width, h: entry.contentRect.height };
    });
    capsObserver.observe(el);
  }
  document.addEventListener("pointerdown", onCapsDocPointerDown, true);
  window.addEventListener("scroll", onCapsViewportChange, true);
  window.addEventListener("resize", onCapsViewportChange);
});
onUnmounted(() => {
  capsObserver?.disconnect();
  capsObserver = null;
  document.removeEventListener("pointerdown", onCapsDocPointerDown, true);
  window.removeEventListener("scroll", onCapsViewportChange, true);
  window.removeEventListener("resize", onCapsViewportChange);
});
</script>

<template>
  <div
    v-if="isCapsVariant"
    ref="capsRoot"
    class="dp-caps"
    :class="{ 'dp-caps--narrow': capsNarrow }"
    :data-tier="capsTier"
    role="group"
    aria-label="Docker 容器"
    tabindex="0"
    @keydown="onCapsKeydown"
    @pointerdown="onCapsPointerDown"
    @pointerup="onCapsPointerUp"
    @pointercancel="onCapsPointerUp"
  >
    <div v-if="capsShowHeader" class="dp-caps-head">
      <span class="dp-caps-title">Docker</span>
      <span v-if="capsShowHeader && containers.length" class="dp-caps-sub"
        >{{ runningCount }}/{{ containers.length }}</span
      >
      <span class="dp-caps-grow"></span>
      <div class="dp-sortwrap">
        <button
          ref="capsSortBtn"
          type="button"
          class="dp-sort"
          :class="{ 'is-active': capsSortActive }"
          aria-haspopup="menu"
          :aria-expanded="capsMenuOpen"
          :aria-label="`排序：${capsSortLabel}`"
          @click.stop="toggleCapsMenu"
        >
          <svg
            viewBox="0 0 16 16"
            fill="none"
            stroke="currentColor"
            stroke-width="1.6"
            stroke-linecap="round"
            aria-hidden="true"
          >
            <path d="M3 4h7M3 8h5M3 12h3" />
          </svg>
        </button>
      </div>
      <div
        v-if="containers.length && capsPageCount > 1"
        class="dp-pager"
        role="group"
        aria-label="容器翻页"
      >
        <button
          type="button"
          class="dp-pg"
          :disabled="capsPage === 0"
          aria-label="上一页"
          @click.stop="capsPrev"
        >
          ‹
        </button>
        <span class="dp-pg-count" aria-live="polite"
          ><b>{{ capsPage + 1 }}</b>/{{ capsPageCount }}</span
        >
        <button
          type="button"
          class="dp-pg"
          :disabled="capsPage >= capsPageCount - 1"
          aria-label="下一页"
          @click.stop="capsNext"
        >
          ›
        </button>
      </div>
    </div>

    <div v-if="errorDisplay && !containers.length" class="dp-caps-state">
      <p>{{ errorDisplay }}</p>
      <button type="button" class="dp-caps-ghost" @click.stop="checkConnection(false)">
        重试
      </button>
    </div>
    <div v-else-if="!containers.length" class="dp-caps-state">
      <p>{{ dockerState === "disabled" ? "Docker 服务已关闭" : "没有发现容器" }}</p>
      <button type="button" class="dp-caps-ghost" @click.stop="checkConnection(false)">
        刷新列表
      </button>
    </div>
    <div v-else class="dp-caps-list">
      <div
        v-for="c in capsPageItems"
        :key="c.Id"
        class="dp-cap"
        :class="`is-${containerTone(c)}`"
        tabindex="0"
        :aria-label="`${normalizeContainerName(c.Names?.[0] || '')} · ${containerStatusLabel(c)}`"
        @click.stop="onCapsuleActivate(c)"
        @keydown.enter.stop.prevent="onCapsuleActivate(c)"
      >
        <i class="dp-cap-dot" aria-hidden="true"></i>
        <b class="dp-cap-name">{{ normalizeContainerName(c.Names?.[0] || "") }}</b>
        <span v-if="capsShowImage" class="dp-cap-img" :title="c.Image">{{ c.Image }}</span>
        <span class="dp-caps-grow"></span>
        <span v-if="capsShowImage && c.hasUpdate" class="dp-cap-flag">可更新</span>
        <span v-if="capsShowMetrics" class="dp-cap-m cpu">{{ capsCpuText(c) }}</span>
        <span v-if="capsShowMetrics" class="dp-cap-m mem">{{ capsMemText(c) }}</span>
        <span v-if="capsShowActions" class="dp-cap-acts">
          <button
            type="button"
            class="dp-cap-act"
            title="重启"
            aria-label="重启容器"
            @click.stop="capsRestart(c)"
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2.2"
              aria-hidden="true"
            >
              <path d="M20 12a8 8 0 1 1-2.34-5.66" />
              <path d="M20 4v5h-5" />
            </svg>
          </button>
          <button
            type="button"
            class="dp-cap-act"
            title="打开"
            aria-label="打开容器页面"
            @click.stop="openContainerUrl(c)"
          >
            <svg
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2.2"
              aria-hidden="true"
            >
              <path d="M14 4h6v6" />
              <path d="M20 4 10 14" />
              <path d="M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5" />
            </svg>
          </button>
        </span>
      </div>
    </div>

    <Teleport to="body">
      <div
        v-if="capsMenuOpen"
        ref="capsMenuRef"
        class="dp-sort-menu"
        :style="capsMenuStyle"
        role="menu"
        aria-label="容器排序"
        @keydown="onCapsMenuKeydown"
        @click.stop
      >
        <button
          type="button"
          role="menuitemradio"
          :aria-checked="capsSort.key === 'state'"
          @click="setCapsSort('state')"
        >
          <span class="mark" aria-hidden="true"><i></i></span>状态<span class="dir">默认</span>
        </button>
        <button
          type="button"
          role="menuitemradio"
          :aria-checked="capsSort.key === 'cpu'"
          @click="setCapsSort('cpu')"
        >
          <span class="mark" aria-hidden="true"><i></i></span>CPU<span class="dir">{{ capsMenuDir("cpu") }}</span>
        </button>
        <button
          type="button"
          role="menuitemradio"
          :aria-checked="capsSort.key === 'mem'"
          @click="setCapsSort('mem')"
        >
          <span class="mark" aria-hidden="true"><i></i></span>内存<span class="dir">{{ capsMenuDir("mem") }}</span>
        </button>
        <button
          type="button"
          role="menuitemradio"
          :aria-checked="capsSort.key === 'name'"
          @click="setCapsSort('name')"
        >
          <span class="mark" aria-hidden="true"><i></i></span>名称<span class="dir">A→Z</span>
        </button>
      </div>
    </Teleport>
  </div>

  <div
    v-else
    class="docker-panel"
    :class="{ 'docker-panel--compact': props.compact }"
  >
    <template v-if="!props.compact">
      <header class="dp-head">
        <div class="dp-brand">
          <span class="dp-mark" aria-hidden="true">D</span>
          <div class="dp-brand-copy">
            <h3>Docker</h3>
            <p class="dp-meta">
              {{ runningCount }} 运行中 · {{ containers.length }} 容器
              <span v-if="dockerInfo"> · {{ dockerInfo.Images }} 镜像</span>
              <span v-if="attentionCount" class="dp-meta-attention"> · {{ attentionCount }} 需关注</span>
            </p>
          </div>
        </div>

        <div class="dp-head-actions">
          <button
            type="button"
            class="dp-icon-btn"
            title="刷新容器列表"
            aria-label="刷新容器列表"
            :disabled="dockerState === 'disabled'"
            @click="() => checkConnection(false)"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
              <path d="M20 7v5h-5" />
              <path d="M19.2 12a7.2 7.2 0 1 1-2.1-5.1L20 9.6" />
            </svg>
          </button>

          <button
            type="button"
            class="dp-primary-btn"
            :disabled="updateStatus?.isChecking || !autoUpdateEnabled || !isDockerFeatureEnabled"
            :title="
              updateStatus?.isChecking
                ? `正在检测 ${updateStatus.checkedCount} / ${updateStatus.totalCount || '?'}`
                : updateStatus?.lastCheck
                  ? `上次检测 ${new Date(updateStatus.lastCheck).toLocaleString()}`
                  : autoUpdateEnabled
                    ? '检测镜像更新'
                    : '请先开启自动升级镜像'
            "
            @click="triggerUpdateCheck"
          >
            <span
              v-if="updateStatus?.isChecking"
              class="dp-spinner"
              aria-hidden="true"
            ></span>
            {{
              updateStatus?.isChecking
                ? `检测中 ${updateStatus.checkedCount}/${updateStatus.totalCount || "?"}`
                : updateStatus?.failures?.length
                  ? "查更新"
                  : "查更新"
            }}
          </button>
        </div>
      </header>

      <div v-if="error" class="dp-warning">{{ errorDisplay }}</div>
    </template>

    <div v-if="error && !containers.length" class="dp-state dp-state--error">
      <p>{{ errorDisplay }}</p>
      <button
        type="button"
        class="dp-secondary-btn"
        :disabled="dockerState === 'disabled'"
        @click="() => checkConnection(false)"
      >
        {{ dockerState === "disabled" ? "已关闭" : "重新检测" }}
      </button>
    </div>

    <div v-else-if="!containers.length && !error" class="dp-state">
      <p>
        {{
          dockerState === "disabled"
            ? "Docker 服务已关闭，开启系统级总开关后才会读取容器状态。"
            : "还没有容器，连接 Docker Engine 后即可读取列表。"
        }}
      </p>
      <button
        type="button"
        class="dp-secondary-btn"
        :disabled="dockerState === 'disabled'"
        @click="() => checkConnection(false)"
      >
        刷新
      </button>
    </div>

    <div v-else class="dp-body">
      <template v-if="!props.compact">
        <div class="dp-tools">
          <div class="dp-segmented" role="group" aria-label="容器状态筛选">
            <input
              :id="`${filterName}-all`"
              v-model="containerFilter"
              type="radio"
              :name="filterName"
              value="all"
            />
            <label :for="`${filterName}-all`">全部</label>
            <input
              :id="`${filterName}-running`"
              v-model="containerFilter"
              type="radio"
              :name="filterName"
              value="running"
            />
            <label :for="`${filterName}-running`">运行中</label>
            <input
              :id="`${filterName}-stopped`"
              v-model="containerFilter"
              type="radio"
              :name="filterName"
              value="stopped"
            />
            <label :for="`${filterName}-stopped`">已停止</label>
            <input
              :id="`${filterName}-attention`"
              v-model="containerFilter"
              type="radio"
              :name="filterName"
              value="attention"
            />
            <label :for="`${filterName}-attention`">需关注</label>
          </div>

          <label class="dp-search">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
              <circle cx="11" cy="11" r="6.5" />
              <path d="m16 16 4 4" />
            </svg>
            <input
              v-model="containerQuery"
              type="search"
              placeholder="搜索容器或镜像"
              aria-label="搜索容器或镜像"
            />
          </label>
        </div>

        <div class="dp-columns" aria-hidden="true">
          <span>容器</span>
          <span>资源</span>
          <span>操作</span>
        </div>
      </template>

      <div class="dp-list custom-scrollbar">
        <article
          v-for="c in visibleContainers"
          :key="c.Id"
          class="dp-row"
        >
          <div class="dp-identity">
            <div class="dp-name-line">
              <strong
                class="dp-name"
                :title="normalizeContainerName(c.Names?.[0] || '')"
              >{{ normalizeContainerName(c.Names?.[0] || "") }}</strong>
              <span class="dp-status" :class="`is-${containerTone(c)}`">
                <i aria-hidden="true"></i>
                {{ containerStatusLabel(c) }}
              </span>
            </div>
            <p v-if="!props.compact" class="dp-sub">
              {{ c.Image }} · {{ c.Status }}
            </p>
            <div class="dp-route">
              <button
                v-if="c.State === 'running' && getContainerLanUrl(c)"
                type="button"
                class="dp-link mono"
                :title="getContainerLanUrl(c)"
                @click="openContainerUrl(c)"
              >{{ cleanHost(getContainerLanUrl(c)) }}</button>
              <span v-else class="dp-route-empty mono">仅内网访问</span>
              <span class="dp-port mono">{{ portSummary(c) }}</span>
            </div>
          </div>

          <div v-if="!props.compact" class="dp-metrics">
            <div class="dp-metric">
              <div class="dp-metric-head">
                <span>CPU</span>
                <strong class="mono">{{ c.stats ? `${c.stats.cpuPercent.toFixed(1)}%` : "无数据" }}</strong>
              </div>
              <div class="dp-meter">
                <i
                  :class="{ hot: c.stats && c.stats.cpuPercent >= 80 }"
                  :style="{ width: c.stats ? `${Math.min(c.stats.cpuPercent, 100)}%` : '0%' }"
                ></i>
              </div>
            </div>
            <div class="dp-metric">
              <div class="dp-metric-head">
                <span>内存</span>
                <strong class="mono">{{ memoryText(c) }}</strong>
              </div>
              <div class="dp-meter mem">
                <i
                  :style="{ width: c.stats ? `${Math.min(c.stats.memPercent, 100)}%` : '0%' }"
                ></i>
              </div>
            </div>
            <p v-if="c.stats && (c.stats.netIO || c.stats.blockIO)" class="dp-foot mono">
              <span v-if="c.stats.netIO">
                网络 ↓{{ formatBytes(c.stats.netIO.rx) }}/s ↑{{ formatBytes(c.stats.netIO.tx) }}/s
              </span>
              <span v-if="c.stats.blockIO">
                磁盘 R{{ formatBytes(c.stats.blockIO.read) }} W{{ formatBytes(c.stats.blockIO.write) }}
              </span>
            </p>
          </div>

          <div v-else class="dp-compact-metrics mono">
            <span>{{ c.stats ? `${c.stats.cpuPercent.toFixed(1)}%` : "无数据" }}</span>
            <span>{{ c.stats ? `${Math.round(c.stats.memUsage / MB)}MB` : "无数据" }}</span>
          </div>

          <div class="dp-actions">
            <button type="button" class="dp-action" @click="runPrimaryAction(c)">
              {{ primaryActionLabel(c) }}
            </button>

            <div
              v-if="!props.compact"
              class="dp-more-wrap"
              :class="{ open: openMenuId === c.Id }"
            >
              <button
                type="button"
                class="dp-more-btn"
                :aria-expanded="openMenuId === c.Id"
                aria-label="更多操作"
                @click.stop="toggleMenu(c.Id)"
              >
                更多
              </button>

              <div v-if="openMenuId === c.Id" class="dp-menu" @click.stop>
                <button
                  v-if="c.State === 'running'"
                  type="button"
                  @click="addToHome(c); closeMenu()"
                >
                  添加到桌面
                </button>
                <button
                  v-if="c.State !== 'running'"
                  type="button"
                  @click="handleAction(c.Id, 'start'); closeMenu()"
                >
                  启动
                </button>
                <button
                  v-if="c.State === 'running'"
                  type="button"
                  @click="handleAction(c.Id, 'stop'); closeMenu()"
                >
                  停止
                </button>
                <button
                  type="button"
                  @click="handleAction(c.Id, 'restart'); closeMenu()"
                >
                  重启
                </button>
                <button
                  type="button"
                  @click="promptPublicHost(c); closeMenu()"
                >
                  公网地址
                </button>
                <label class="dp-menu-check">
                  禁止升级
                  <input
                    type="checkbox"
                    :checked="isAutoUpdateDisabled(c.Id)"
                    @change="toggleAutoUpdateDisabled(c.Id, ($event.target as HTMLInputElement).checked)"
                  />
                </label>

                <div v-if="editingPublicId === c.Id" class="dp-public-edit">
                  <input
                    v-model="publicHostTemp"
                    type="text"
                    placeholder="https://example.com"
                    aria-label="公网地址"
                    @keydown.enter.prevent="savePublicHost(c)"
                    @keydown.esc.prevent="cancelPublicHost"
                  />
                  <div class="dp-public-actions">
                    <button type="button" @click="savePublicHost(c)">保存</button>
                    <button type="button" @click="cancelPublicHost">取消</button>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </article>

        <p v-if="!visibleContainers.length" class="dp-no-match">没有匹配的容器</p>
      </div>
    </div>

    <div v-if="toastMessage" class="dp-toast" role="status">{{ toastMessage }}</div>
  </div>
</template>

<style scoped>
.docker-panel {
  --dp-ink: #111827;
  --dp-muted: #6b7280;
  --dp-faint: #9ca3af;
  --dp-line: #e5e7eb;
  --dp-soft: #f8fafc;
  --dp-surface: #ffffff;
  --dp-action: #3b82f6;
  --dp-signal: #0052d9;
  --dp-ok: #166534;
  --dp-warn: #92400e;
  --dp-bad: #b91c1c;
  --dp-ease: cubic-bezier(0.22, 1, 0.36, 1);

  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  color: var(--dp-ink);
  font-size: 15px;
  line-height: 1.6;
}

:global(.dark) .docker-panel {
  --dp-ink: #e2e8f0;
  --dp-muted: #94a3b8;
  --dp-faint: #64748b;
  --dp-line: #334155;
  --dp-soft: #172235;
  --dp-surface: #1f2937;
  --dp-action: #60a5fa;
  --dp-signal: #93c5fd;
  --dp-ok: #86efac;
  --dp-warn: #fcd34d;
  --dp-bad: #fca5a5;
}

.docker-panel:not(.docker-panel--compact) {
  padding: 16px;
  border: 1px solid var(--dp-line);
  border-radius: 16px;
  background: var(--dp-surface);
}

.docker-panel--compact {
  background: transparent;
}

.dp-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding-bottom: 14px;
  border-bottom: 1px solid var(--dp-line);
  flex: none;
}

.dp-brand {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.dp-mark {
  width: 30px;
  height: 30px;
  border-radius: 8px;
  background: var(--dp-ink);
  color: var(--dp-surface);
  display: grid;
  place-items: center;
  font-size: 13px;
  font-weight: 800;
  flex: none;
}

.dp-brand-copy h3 {
  font-size: 19px;
  line-height: 1.3;
  letter-spacing: -0.02em;
  font-weight: 700;
}

.dp-meta {
  color: var(--dp-muted);
  font-size: 13px;
  line-height: 1.4;
}

.dp-meta-attention {
  color: var(--dp-warn);
}

.dp-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: none;
}

.dp-icon-btn,
.dp-primary-btn,
.dp-secondary-btn,
.dp-action,
.dp-more-btn,
.dp-public-actions button {
  border-radius: 8px;
  font-size: 13px;
  line-height: 1.4;
  font-weight: 650;
  transition:
    background-color 160ms var(--dp-ease),
    border-color 160ms var(--dp-ease),
    color 160ms var(--dp-ease);
}

.dp-icon-btn {
  width: 34px;
  height: 34px;
  display: grid;
  place-items: center;
  border: 1px solid var(--dp-line);
  background: transparent;
  color: var(--dp-muted);
}

.dp-icon-btn svg {
  width: 16px;
  height: 16px;
}

.dp-icon-btn:hover:not(:disabled) {
  color: var(--dp-action);
  border-color: var(--dp-action);
}

.dp-primary-btn {
  min-height: 34px;
  padding: 7px 12px;
  border: 1px solid var(--dp-action);
  background: var(--dp-action);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.dp-primary-btn:hover:not(:disabled) {
  background: #2563eb;
}

.dp-secondary-btn {
  min-height: 34px;
  padding: 7px 12px;
  border: 1px solid var(--dp-line);
  background: transparent;
  color: var(--dp-ink);
}

.dp-secondary-btn:hover:not(:disabled) {
  border-color: var(--dp-action);
  color: var(--dp-action);
}

.dp-primary-btn:disabled,
.dp-icon-btn:disabled,
.dp-secondary-btn:disabled {
  opacity: 0.5;
  cursor: default;
}

.dp-spinner {
  width: 12px;
  height: 12px;
  border-radius: 50%;
  border: 2px solid currentColor;
  border-top-color: transparent;
  animation: dp-spin 700ms linear infinite;
}

@keyframes dp-spin {
  to { transform: rotate(360deg); }
}

.dp-warning {
  margin-top: 10px;
  padding: 8px 10px;
  border: 1px solid var(--dp-line);
  border-radius: 8px;
  background: var(--dp-soft);
  color: var(--dp-warn);
  font-size: 13px;
  flex: none;
}

.dp-state {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 12px;
  padding: 24px 12px;
  text-align: center;
  color: var(--dp-muted);
  font-size: 13px;
}

.dp-state--error {
  color: var(--dp-bad);
}

.dp-body {
  min-height: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
}

.dp-tools {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding: 12px 0 10px;
  flex: none;
}

.dp-segmented {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 3px;
  border-radius: 8px;
  background: var(--dp-soft);
}

.dp-segmented input {
  position: absolute;
  opacity: 0;
  pointer-events: none;
}

.dp-segmented label {
  padding: 4px 9px;
  border-radius: 6px;
  color: var(--dp-muted);
  font-size: 13px;
  cursor: pointer;
  transition:
    background-color 160ms var(--dp-ease),
    color 160ms var(--dp-ease);
}

.dp-segmented input:checked + label {
  background: var(--dp-surface);
  color: var(--dp-ink);
  font-weight: 650;
  box-shadow: 0 1px 2px rgb(17 24 39 / 0.08);
}

.dp-search {
  flex: 1 1 180px;
  max-width: 240px;
  min-height: 34px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 10px;
  border: 1px solid var(--dp-line);
  border-radius: 8px;
  color: var(--dp-muted);
}

.dp-search svg {
  width: 15px;
  height: 15px;
  flex: none;
}

.dp-search input {
  width: 100%;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--dp-ink);
  font-size: 13px;
}

.dp-columns,
.dp-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(190px, 0.85fr) 124px;
  gap: 16px;
  align-items: center;
}

.dp-columns {
  padding: 8px 0;
  border-bottom: 1px solid var(--dp-line);
  color: var(--dp-muted);
  font-size: 13px;
  flex: none;
}

.dp-columns span:last-child {
  text-align: right;
}

.dp-list {
  min-height: 0;
  flex: 1;
  overflow-y: auto;
}

.dp-row {
  padding: 13px 0;
  border-bottom: 1px solid var(--dp-line);
}

.dp-row:last-child {
  border-bottom: 0;
}

.dp-identity {
  min-width: 0;
}

.dp-name-line {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex-wrap: wrap;
}

.dp-name {
  min-width: 0;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 700;
}

.dp-status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  white-space: nowrap;
}

.dp-status i {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: currentColor;
  flex: none;
}

.dp-status.is-ok { color: var(--dp-ok); }
.dp-status.is-stopped { color: var(--dp-muted); }
.dp-status.is-attention { color: var(--dp-warn); }

.dp-sub {
  margin-top: 3px;
  color: var(--dp-muted);
  font-size: 13px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dp-route {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  margin-top: 4px;
  font-size: 13px;
  color: var(--dp-muted);
}

.dp-link {
  border: 0;
  background: transparent;
  padding: 0;
  color: var(--dp-signal);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dp-link:hover {
  text-decoration: underline;
}

.dp-route-empty {
  color: var(--dp-faint);
}

.dp-port {
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--dp-soft);
  color: var(--dp-muted);
  white-space: nowrap;
}

.dp-metrics {
  min-width: 0;
}

.dp-metric-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 10px;
  font-size: 13px;
}

.dp-metric-head span {
  color: var(--dp-muted);
}

.dp-metric-head strong {
  font-weight: 650;
}

.dp-meter {
  height: 6px;
  margin: 4px 0 7px;
  border-radius: 4px;
  background: var(--dp-soft);
  overflow: hidden;
}

.dp-meter i {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--dp-action);
  transition: width 220ms var(--dp-ease);
}

.dp-meter i.hot {
  background: var(--dp-warn);
}

.dp-meter.mem i {
  background: #6366f1;
}

.dp-foot {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  color: var(--dp-muted);
  font-size: 13px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dp-compact-metrics {
  display: flex;
  gap: 8px;
  color: var(--dp-muted);
  font-size: 13px;
  white-space: nowrap;
}

.dp-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
  position: relative;
}

.dp-action {
  min-height: 32px;
  padding: 6px 10px;
  border: 1px solid var(--dp-line);
  background: transparent;
  color: var(--dp-ink);
  white-space: nowrap;
}

.dp-action:hover {
  border-color: var(--dp-action);
  color: var(--dp-action);
}

.dp-more-btn {
  min-height: 32px;
  padding: 6px 8px;
  border: 0;
  background: transparent;
  color: var(--dp-muted);
  white-space: nowrap;
}

.dp-more-btn:hover,
.dp-more-wrap.open .dp-more-btn {
  background: var(--dp-soft);
  color: var(--dp-ink);
}

.dp-menu {
  position: absolute;
  top: calc(100% + 6px);
  right: 0;
  z-index: 20;
  width: 180px;
  padding: 5px;
  border: 1px solid var(--dp-line);
  border-radius: 10px;
  background: var(--dp-surface);
  box-shadow: 0 18px 38px rgb(15 23 42 / 0.18);
}

.dp-menu button,
.dp-menu-check {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 7px 9px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--dp-ink);
  font-size: 13px;
  text-align: left;
}

.dp-menu button:hover,
.dp-menu-check:hover {
  background: var(--dp-soft);
}

.dp-menu-check input {
  accent-color: var(--dp-signal);
}

.dp-public-edit {
  padding: 8px;
  border-top: 1px solid var(--dp-line);
}

.dp-public-edit input {
  width: 100%;
  min-height: 32px;
  padding: 5px 8px;
  border: 1px solid var(--dp-line);
  border-radius: 8px;
  background: var(--dp-surface);
  color: var(--dp-ink);
  font-size: 13px;
}

.dp-public-actions {
  display: flex;
  gap: 6px;
  margin-top: 6px;
}

.dp-public-actions button {
  flex: 1;
  min-height: 28px;
  padding: 4px 8px;
  border: 1px solid var(--dp-line);
  background: transparent;
  color: var(--dp-ink);
}

.dp-no-match {
  padding: 28px 12px;
  color: var(--dp-muted);
  font-size: 13px;
  text-align: center;
}

.dp-toast {
  position: absolute;
  right: 16px;
  bottom: 16px;
  z-index: 30;
  max-width: 260px;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--dp-ink);
  color: var(--dp-surface);
  font-size: 13px;
}

.custom-scrollbar::-webkit-scrollbar { width: 4px; }
.custom-scrollbar::-webkit-scrollbar-track { background: transparent; }
.custom-scrollbar::-webkit-scrollbar-thumb {
  background: var(--dp-line);
  border-radius: 2px;
}
.custom-scrollbar::-webkit-scrollbar-thumb:hover { background: var(--dp-faint); }

:focus-visible {
  outline: 2px solid var(--dp-signal);
  outline-offset: 2px;
}

@media (max-width: 720px) {
  .dp-columns,
  .dp-row {
    grid-template-columns: minmax(0, 1fr);
    gap: 8px;
  }

  .dp-columns span:not(:first-child) {
    display: none;
  }

  .dp-actions {
    justify-content: flex-start;
  }

  .dp-head {
    flex-direction: column;
  }

  .dp-head-actions {
    align-self: stretch;
  }

  .dp-search {
    max-width: none;
  }
}

/* ---------- 胶囊形态（桌面网格） ---------- */
.dp-caps {
  --cap-h: 28px;
  --cap-gap: 6px;
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  padding: 10px 12px;
  border-radius: 18px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(9, 15, 27, 0.34);
  -webkit-backdrop-filter: blur(20px) saturate(1.35);
  backdrop-filter: blur(20px) saturate(1.35);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.1), 0 14px 34px -18px rgba(2, 6, 23, 0.75);
  color: #f7fafc;
  font-size: 13px;
  line-height: 1.4;
  font-variant-numeric: tabular-nums;
  overflow: hidden;
}
.dp-caps--narrow {
  --cap-h: 34px;
  padding: 8px;
}
.dp-caps:focus-visible {
  outline: 2px solid #bfdbfe;
  outline-offset: 2px;
}

.dp-caps-head {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 22px;
  flex: none;
}
.dp-caps-title {
  font-size: 13px;
  font-weight: 600;
  letter-spacing: -0.01em;
  white-space: nowrap;
}
.dp-caps-sub {
  font-size: 11px;
  color: rgba(247, 250, 252, 0.66);
  white-space: nowrap;
}
.dp-caps-grow {
  flex: 1 1 auto;
  min-width: 4px;
}

.dp-pager {
  display: flex;
  align-items: center;
  gap: 2px;
  flex: none;
}
.dp-pg {
  width: 18px;
  height: 18px;
  padding: 0;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.08);
  color: rgba(247, 250, 252, 0.66);
  display: flex;
  align-items: center;
  justify-content: center;
  font-family: inherit;
  font-size: 13px;
  font-weight: 500;
  line-height: 1;
  cursor: pointer;
  transition:
    background-color 140ms cubic-bezier(0.22, 1, 0.36, 1),
    color 140ms cubic-bezier(0.22, 1, 0.36, 1);
}
.dp-pg:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.18);
  color: #f7fafc;
}
.dp-pg:disabled {
  opacity: 0.35;
  cursor: default;
}
.dp-pg-count {
  font-size: 11px;
  color: rgba(247, 250, 252, 0.66);
  padding: 0 3px;
  white-space: nowrap;
}
.dp-pg-count b {
  color: #f7fafc;
  font-weight: 600;
}

.dp-caps-list {
  display: flex;
  flex-direction: column;
  gap: var(--cap-gap);
  min-height: 0;
  flex: 1 1 auto;
  overflow: hidden;
}
.dp-cap {
  display: flex;
  align-items: center;
  gap: 8px;
  height: var(--cap-h);
  flex: none;
  padding: 0 10px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.07);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.05);
  cursor: pointer;
  transition:
    background-color 140ms cubic-bezier(0.22, 1, 0.36, 1),
    border-color 140ms cubic-bezier(0.22, 1, 0.36, 1);
}
.dp-cap:hover {
  background: rgba(255, 255, 255, 0.13);
  border-color: rgba(255, 255, 255, 0.18);
}
.dp-cap:focus-visible {
  outline: 2px solid #bfdbfe;
  outline-offset: 2px;
}
.dp-cap-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #74e0a4;
  flex: none;
}
.dp-cap.is-attention .dp-cap-dot {
  background: #fbcb62;
}
.dp-cap.is-stopped {
  background: rgba(255, 255, 255, 0.04);
}
.dp-cap.is-stopped .dp-cap-dot {
  background: transparent;
  box-shadow: inset 0 0 0 1.5px rgba(255, 255, 255, 0.35);
}
.dp-cap.is-stopped .dp-cap-name {
  color: rgba(247, 250, 252, 0.66);
}
.dp-cap-name {
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-width: 44px;
}
.dp-caps--narrow .dp-cap-name {
  min-width: 0;
}
.dp-cap-img {
  font-size: 11px;
  color: rgba(247, 250, 252, 0.42);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-width: 0;
  max-width: 40%;
  flex: 0 1 auto;
}
.dp-cap-flag {
  font-size: 11px;
  color: #8ec0ff;
  flex: none;
}
.dp-cap-m {
  font-size: 11px;
  color: rgba(247, 250, 252, 0.66);
  flex: none;
  text-align: right;
}
.dp-cap-m.cpu {
  width: 38px;
}
.dp-cap-m.mem {
  width: 44px;
}
.dp-cap-acts {
  display: flex;
  gap: 4px;
  width: 36px;
  justify-content: flex-end;
  opacity: 0;
  transition: opacity 140ms cubic-bezier(0.22, 1, 0.36, 1);
}
.dp-cap:hover .dp-cap-acts,
.dp-cap:focus-within .dp-cap-acts {
  opacity: 1;
}
.dp-cap-act {
  width: 16px;
  height: 16px;
  padding: 0;
  border: 0;
  border-radius: 5px;
  background: rgba(255, 255, 255, 0.18);
  color: rgba(247, 250, 252, 0.9);
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}
.dp-cap-act:hover {
  background: rgba(255, 255, 255, 0.3);
}
.dp-cap-act svg {
  width: 10px;
  height: 10px;
}

.dp-caps-foot {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 18px;
  flex: none;
  margin-top: auto;
  padding-top: 3px;
  border-top: 1px solid rgba(255, 255, 255, 0.08);
  font-size: 11px;
  color: rgba(247, 250, 252, 0.42);
  white-space: nowrap;
}
.dp-caps--narrow .dp-caps-foot {
  border-top: 0;
  padding-top: 0;
}
.dp-caps-health {
  color: rgba(247, 250, 252, 0.66);
}

.dp-caps-state {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 8px;
  text-align: center;
}
.dp-caps-state p {
  margin: 0;
  font-size: 11px;
  color: rgba(247, 250, 252, 0.66);
}
.dp-caps-ghost {
  border: 1px solid rgba(255, 255, 255, 0.22);
  background: rgba(255, 255, 255, 0.1);
  color: #f7fafc;
  border-radius: 8px;
  padding: 5px 10px;
  font-family: inherit;
  font-size: 11px;
  font-weight: 500;
  line-height: 1;
  cursor: pointer;
}
.dp-caps-ghost:hover {
  background: rgba(255, 255, 255, 0.18);
}

/* ---------- 三档密度：高度决定胶囊与字号 ---------- */
.dp-caps {
  --head-h: 22px;
  --foot-h: 18px;
  --fs-title: 13px;
  --fs-body: 13px;
  --fs-label: 11px;
}
.dp-caps[data-tier="m"] {
  --cap-h: 24px;
  --cap-gap: 5px;
  --head-h: 20px;
  --foot-h: 16px;
  --fs-title: 12.5px;
  --fs-body: 12px;
  --fs-label: 10.5px;
}
.dp-caps[data-tier="s"] {
  --cap-h: 18px;
  --cap-gap: 4px;
  --head-h: 18px;
  --foot-h: 14px;
  --fs-title: 12px;
  --fs-body: 11.5px;
  --fs-label: 10px;
  padding: 8px 10px;
}
.dp-caps.dp-caps--narrow {
  --cap-h: 34px;
  --cap-gap: 6px;
  --head-h: 18px;
  --foot-h: 16px;
  padding: 8px;
}
.dp-caps-head {
  height: var(--head-h);
}
.dp-caps-title {
  font-size: var(--fs-title);
}
.dp-caps-sub,
.dp-pg-count,
.dp-cap-img,
.dp-cap-flag,
.dp-cap-m,
.dp-caps-foot,
.dp-caps-state p {
  font-size: var(--fs-label);
}
.dp-cap-name {
  font-size: var(--fs-body);
}
.dp-caps-foot {
  height: var(--foot-h);
}
.dp-caps[data-tier="s"] .dp-cap-name {
  min-width: 40px;
}
.dp-caps[data-tier="s"] .dp-cap-acts,
.dp-caps[data-tier="s"] .dp-cap-img {
  display: none;
}

/* ---------- 排序图标与菜单 ---------- */
.dp-sortwrap {
  position: relative;
  display: flex;
  align-items: center;
  flex: none;
}
.dp-sort {
  width: 18px;
  height: 18px;
  padding: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px solid rgba(255, 255, 255, 0.14);
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.07);
  color: rgba(247, 250, 252, 0.66);
  cursor: pointer;
  transition:
    background-color 140ms cubic-bezier(0.22, 1, 0.36, 1),
    color 140ms cubic-bezier(0.22, 1, 0.36, 1),
    border-color 140ms cubic-bezier(0.22, 1, 0.36, 1);
}
.dp-sort:hover {
  background: rgba(255, 255, 255, 0.16);
  color: #f7fafc;
}
.dp-sort.is-active {
  color: #8ec0ff;
  border-color: rgba(142, 192, 255, 0.45);
  background: rgba(142, 192, 255, 0.12);
}
.dp-sort svg {
  width: 11px;
  height: 11px;
}
.dp-sort-menu {
  position: fixed;
  z-index: 60;
  width: 128px;
  padding: 4px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(12, 19, 34, 0.94);
  color: rgba(247, 250, 252, 0.66);
  font-size: 11px;
  -webkit-backdrop-filter: blur(18px) saturate(1.3);
  backdrop-filter: blur(18px) saturate(1.3);
  box-shadow: 0 18px 36px -20px rgba(2, 6, 23, 0.9);
}
.dp-sort-menu button {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  height: 24px;
  padding: 0 7px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  font-family: inherit;
  font-size: 11px;
  font-weight: 500;
  line-height: 1;
  text-align: left;
  cursor: pointer;
  transition:
    background-color 120ms cubic-bezier(0.22, 1, 0.36, 1),
    color 120ms cubic-bezier(0.22, 1, 0.36, 1);
}
.dp-sort-menu button:hover {
  background: rgba(255, 255, 255, 0.1);
  color: #f7fafc;
}
.dp-sort-menu button[aria-checked="true"] {
  background: rgba(255, 255, 255, 0.08);
  color: #f7fafc;
}
.dp-sort-menu .mark {
  width: 9px;
  height: 9px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #8ec0ff;
  flex: none;
}
.dp-sort-menu .mark i {
  width: 4px;
  height: 4px;
  border-radius: 50%;
  background: currentColor;
  display: none;
}
.dp-sort-menu button[aria-checked="true"] .mark i {
  display: block;
}
.dp-sort-menu .dir {
  margin-left: auto;
  font-size: 9px;
  color: rgba(247, 250, 252, 0.42);
}

/* ---------- 极简版：去描边、去底色、无页尾 ---------- */
.dp-caps {
  --cap-h: 30px;
  --cap-gap: 2px;
  --head-h: 22px;
  --fs-title: 13px;
  --fs-body: 12.5px;
  --fs-label: 10.5px;
  border: 0;
  border-radius: 16px;
  background: rgba(9, 15, 27, 0.22);
  box-shadow: none;
  padding: 8px 10px;
  -webkit-backdrop-filter: blur(18px) saturate(1.2);
  backdrop-filter: blur(18px) saturate(1.2);
}
.dp-caps[data-tier="m"] {
  --cap-h: 26px;
  --cap-gap: 2px;
  --head-h: 20px;
  --fs-title: 12.5px;
  --fs-body: 12px;
  --fs-label: 10px;
}
.dp-caps[data-tier="s"] {
  --cap-h: 22px;
  --cap-gap: 1px;
  --head-h: 18px;
  --fs-title: 12px;
  --fs-body: 11.5px;
  --fs-label: 10px;
  padding: 8px 10px;
}
.dp-caps.dp-caps--narrow {
  --cap-h: 34px;
  --cap-gap: 6px;
  --head-h: 18px;
  padding: 8px;
}
.dp-caps-sub {
  color: rgba(247, 250, 252, 0.34);
}
.dp-cap {
  border: 0;
  background: transparent;
  padding: 0 8px;
  box-shadow: none;
}
.dp-cap:hover {
  background: rgba(255, 255, 255, 0.06);
  border-color: transparent;
}
.dp-cap-dot {
  width: 4px;
  height: 4px;
  background: transparent;
}
.dp-cap.is-attention .dp-cap-dot {
  background: #f2c15c;
}
.dp-cap.is-stopped {
  background: transparent;
  opacity: 0.55;
}
.dp-cap.is-stopped .dp-cap-dot {
  background: transparent;
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.3);
}
.dp-cap-img,
.dp-cap-m {
  color: rgba(247, 250, 252, 0.34);
}
.dp-cap-flag {
  color: #9ec5ff;
}
.dp-pg {
  width: 14px;
  height: 14px;
  border: 0;
  background: transparent;
  opacity: 0;
  transition:
    opacity 140ms cubic-bezier(0.22, 1, 0.36, 1),
    color 140ms cubic-bezier(0.22, 1, 0.36, 1);
}
.dp-caps:hover .dp-pg,
.dp-pg:focus-visible {
  opacity: 1;
}
.dp-caps:hover .dp-pg:disabled {
  opacity: 0.25;
}
.dp-sort {
  width: 16px;
  height: 16px;
  border: 0;
  background: transparent;
  opacity: 0.55;
}
.dp-caps:hover .dp-sort {
  opacity: 1;
}
.dp-sort.is-active {
  color: #9ec5ff;
  opacity: 1;
}
.dp-sort svg {
  width: 12px;
  height: 12px;
}
.dp-sort-menu {
  border: 0;
  background: rgba(10, 16, 28, 0.9);
  box-shadow: 0 16px 32px -18px rgba(2, 6, 23, 0.85);
}

@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after {
    animation-duration: 0.01ms !important;
    transition-duration: 0.01ms !important;
  }
}
</style>
