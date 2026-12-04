<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useMainStore } from "../stores/main";
import type { RssCategory, RssFeed, WidgetConfig } from "@/types";

const store = useMainStore();
const props = defineProps<{ embedded?: boolean }>();
const RSS_COLLAPSED_STORAGE_KEY = "flatnas-rss-settings-collapsed";

const rssWidget = computed(() => store.widgets.find((w: WidgetConfig) => w.type === "rss"));
const rssFeeds = computed(() => (Array.isArray(store.rssFeeds) ? store.rssFeeds : []));
const rssCategories = computed(() => (Array.isArray(store.rssCategories) ? store.rssCategories : []));
const rssCollapsed = ref(true);

const quickFeed = ref({
  title: "",
  url: "",
  category: "",
  enable: true,
  isPublic: true,
});

const importText = ref("");
const importCategory = ref("");
const importEnable = ref(true);
const importPublic = ref(true);
const newCategoryName = ref("");
const importFeedback = ref<{ type: "success" | "error" | "info"; text: string } | null>(null);
const importFetchingTitles = ref(false);

const ensureArrays = () => {
  if (!Array.isArray(store.rssFeeds)) {
    store.rssFeeds = [];
  }
  if (!Array.isArray(store.rssCategories)) {
    store.rssCategories = [];
  }
};

const createId = (prefix: string) =>
  `${prefix}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;

const normalizeText = (value?: string) => (value || "").trim();

const normalizeUrl = (value: string) => value.trim();

const looksLikeUrl = (value: string) => {
  const trimmed = normalizeUrl(value);
  if (!trimmed || /\s/.test(trimmed)) {
    return false;
  }
  return /^(https?:\/\/|feed:\/\/|localhost(?::\d+)?(?:\/|$)|[\w.-]+\.[A-Za-z]{2,}(?:[/:?#]|$))/i.test(
    trimmed,
  );
};

const buildFallbackTitle = (value: string) => {
  const trimmed = normalizeUrl(value);
  if (!trimmed) {
    return "未命名订阅源";
  }
  try {
    const url = new URL(trimmed.includes("://") ? trimmed : `https://${trimmed}`);
    return url.hostname.replace(/^www\./, "") || trimmed;
  } catch {
    return trimmed;
  }
};

const upsertCategory = (name: string) => {
  const normalized = normalizeText(name);
  if (!normalized) {
    return;
  }
  ensureArrays();
  const exists = rssCategories.value.some((category) => normalizeText(category.name) === normalized);
  if (!exists) {
    store.rssCategories = [
      ...rssCategories.value,
      {
        id: createId("rss-cat"),
        name: normalized,
        feeds: [],
      },
    ];
  }
};

const sanitizeFeed = (feed: RssFeed) => {
  feed.url = normalizeUrl(feed.url);
  feed.title = normalizeText(feed.title) || buildFallbackTitle(feed.url);
  feed.category = normalizeText(feed.category);
  feed.tags = Array.isArray(feed.tags)
    ? feed.tags.map((tag) => normalizeText(tag)).filter(Boolean)
    : [];
  if (feed.category) {
    upsertCategory(feed.category);
  }
};

// 订阅源/分类的每次变更都要立即落库，否则关闭设置后被服务器旧数据盖回
const persist = () => {
  store.markDirty();
  void store.saveData();
};

const touchFeeds = () => {
  store.rssFeeds = [...rssFeeds.value];
  persist();
};

const addCategory = () => {
  const normalized = normalizeText(newCategoryName.value);
  if (!normalized) {
    return;
  }
  upsertCategory(normalized);
  newCategoryName.value = "";
  persist();
};

const removeCategory = (category: RssCategory) => {
  const normalized = normalizeText(category.name);
  if (!normalized) {
    return;
  }
  if (!confirm(`确定删除分类“${normalized}”吗？关联订阅源的分类将被清空。`)) {
    return;
  }
  store.rssCategories = rssCategories.value.filter((item) => item.id !== category.id);
  store.rssFeeds = rssFeeds.value.map((feed) =>
    normalizeText(feed.category) === normalized
      ? { ...feed, category: "" }
      : feed,
  );
  persist();
};

const addSingleFeed = () => {
  const url = normalizeUrl(quickFeed.value.url);
  if (!url) {
    importFeedback.value = { type: "error", text: "请填写 RSS 地址后再新增。" };
    return;
  }
  ensureArrays();
  const duplicate = rssFeeds.value.find((feed) => normalizeUrl(feed.url) === url);
  if (duplicate) {
    importFeedback.value = { type: "info", text: "该 RSS 地址已存在，未重复新增。" };
    return;
  }
  const category = normalizeText(quickFeed.value.category);
  if (category) {
    upsertCategory(category);
  }
  store.rssFeeds = [
    {
      id: createId("rss"),
      title: normalizeText(quickFeed.value.title) || buildFallbackTitle(url),
      url,
      category,
      tags: [],
      enable: quickFeed.value.enable,
      isPublic: quickFeed.value.isPublic,
    },
    ...rssFeeds.value,
  ];
  persist();
  quickFeed.value = {
    title: "",
    url: "",
    category: "",
    enable: true,
    isPublic: true,
  };
  importFeedback.value = { type: "success", text: "订阅源已新增。" };
};

const parseImportLine = (line: string) => {
  const trimmed = line.trim();
  if (!trimmed) {
    return null;
  }
  const parts = trimmed.split(/\s+/);
  const lastPart = parts[parts.length - 1];
  if (parts.length >= 2 && looksLikeUrl(lastPart)) {
    const title = normalizeText(trimmed.slice(0, trimmed.lastIndexOf(lastPart)));
    if (title) {
      return {
        title,
        url: normalizeUrl(lastPart),
      };
    }
  }
  const pipeMatch = trimmed.match(/^(.*?)\s*\|\s*(\S+)$/);
  if (pipeMatch && looksLikeUrl(pipeMatch[2])) {
    return {
      title: normalizeText(pipeMatch[1]),
      url: normalizeUrl(pipeMatch[2]),
    };
  }
  const commaMatch = trimmed.match(/^(.*?)\s*[,，]\s*(\S+)$/);
  if (commaMatch && looksLikeUrl(commaMatch[2])) {
    return {
      title: normalizeText(commaMatch[1]),
      url: normalizeUrl(commaMatch[2]),
    };
  }
  if (looksLikeUrl(trimmed)) {
    return {
      title: "",
      url: normalizeUrl(trimmed),
    };
  }
  return null;
};

const fetchRemoteFeedTitle = async (url: string) => {
  const res = await fetch(`/api/rss/meta?url=${encodeURIComponent(url)}`, {
    cache: "no-store",
  });
  const payload = (await res.json()) as {
    success?: boolean;
    data?: { title?: string };
  };
  if (!res.ok || !payload.success) {
    throw new Error("Failed to fetch feed title");
  }
  return normalizeText(payload.data?.title);
};

const importFeeds = async () => {
  const lines = importText.value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  if (lines.length === 0) {
    importFeedback.value = { type: "error", text: "请先粘贴要导入的 RSS 文本。" };
    return;
  }

  ensureArrays();
  const nextFeeds = [...rssFeeds.value];
  const byUrl = new Map(nextFeeds.map((feed) => [normalizeUrl(feed.url), feed]));
  const defaultCategory = normalizeText(importCategory.value);
  const invalidLines: string[] = [];
  let created = 0;
  let updated = 0;
  let skipped = 0;
  const importedFeeds: RssFeed[] = [];

  for (const line of lines) {
    const parsed = parseImportLine(line);
    if (!parsed) {
      invalidLines.push(line);
      continue;
    }

    const existing = byUrl.get(parsed.url);
    if (existing) {
      let changed = false;
      if (parsed.title && normalizeText(existing.title) !== parsed.title) {
        existing.title = parsed.title;
        changed = true;
      }
      if (defaultCategory && normalizeText(existing.category) !== defaultCategory) {
        existing.category = defaultCategory;
        changed = true;
      }
      if (changed) {
        sanitizeFeed(existing);
        updated += 1;
        importedFeeds.push(existing);
      } else {
        skipped += 1;
        importedFeeds.push(existing);
      }
      continue;
    }

    const feed: RssFeed = {
      id: createId("rss"),
      title: parsed.title || buildFallbackTitle(parsed.url),
      url: parsed.url,
      category: defaultCategory,
      tags: [],
      enable: importEnable.value,
      isPublic: importPublic.value,
    };
    sanitizeFeed(feed);
    nextFeeds.push(feed);
    byUrl.set(feed.url, feed);
    created += 1;
    importedFeeds.push(feed);
  }

  if (defaultCategory) {
    upsertCategory(defaultCategory);
  }

  store.rssFeeds = nextFeeds;
  persist();

  const parts = [`新增 ${created} 条`, `更新 ${updated} 条`, `跳过 ${skipped} 条`];
  if (invalidLines.length > 0) {
    parts.push(`无效 ${invalidLines.length} 行`);
  }
  importFeedback.value = {
    type: invalidLines.length > 0 ? "info" : "success",
    text: parts.join("，"),
  };

  if (created > 0 || updated > 0) {
    importText.value = "";
  }

  if (importedFeeds.length === 0) {
    return;
  }

  importFetchingTitles.value = true;
  const titleResults = await Promise.allSettled(
    importedFeeds.map(async (feed) => {
      const remoteTitle = await fetchRemoteFeedTitle(feed.url);
      return {
        feed,
        remoteTitle,
      };
    }),
  );

  let titleUpdated = 0;
  for (const result of titleResults) {
    if (result.status !== "fulfilled") {
      continue;
    }
    const { feed, remoteTitle } = result.value;
    if (remoteTitle && remoteTitle !== normalizeText(feed.title)) {
      feed.title = remoteTitle;
      titleUpdated += 1;
    }
  }

  if (titleUpdated > 0) {
    store.rssFeeds = [...nextFeeds];
    persist();
  }

  if (titleUpdated > 0) {
    importFeedback.value = {
      type: "success",
      text: `${parts.join("，")}，已自动更新 ${titleUpdated} 个真实标题`,
    };
  } else if (importedFeeds.length > 0) {
    importFeedback.value = {
      type: importFeedback.value?.type || "info",
      text: `${parts.join("，")}，未获取到新的远端标题`,
    };
  }
  importFetchingTitles.value = false;
};

const deleteFeed = (id: string) => {
  if (!confirm("确定删除此订阅源吗？")) {
    return;
  }
  store.rssFeeds = rssFeeds.value.filter((feed) => feed.id !== id);
  persist();
};

const toggleWidgetDirty = () => {
  persist();
};

const openInApp = computed({
  get: () => store.appConfig.rssOpenInApp === true,
  set: (value: boolean) => {
    store.appConfig.rssOpenInApp = value;
    persist();
  },
});

const opmlInputRef = ref<HTMLInputElement | null>(null);

const escapeXml = (value: string) =>
  String(value || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");

const buildOpml = () => {
  const groups = new Map<string, RssFeed[]>();
  for (const feed of rssFeeds.value) {
    const key = normalizeText(feed.category);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key)?.push(feed);
  }
  const blocks: string[] = [];
  for (const [category, feeds] of groups) {
    const outlines = feeds
      .map(
        (feed) =>
          `      <outline type="rss" text="${escapeXml(feed.title)}" title="${escapeXml(feed.title)}" xmlUrl="${escapeXml(feed.url)}"` +
          `${category ? ` category="${escapeXml(category)}"` : ""} />`,
      )
      .join("\n");
    if (category) {
      blocks.push(`    <outline text="${escapeXml(category)}" title="${escapeXml(category)}">\n${outlines}\n    </outline>`);
    } else {
      blocks.push(outlines);
    }
  }
  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<opml version="2.0">',
    "  <head>",
    "    <title>FlatNas RSS 订阅</title>",
    `    <dateCreated>${new Date().toUTCString()}</dateCreated>`,
    "  </head>",
    "  <body>",
    blocks.join("\n"),
    "  </body>",
    "</opml>",
    "",
  ].join("\n");
};

const exportOpml = () => {
  if (!rssFeeds.value.length) {
    importFeedback.value = { type: "info", text: "当前没有可导出的订阅源。" };
    return;
  }
  const blob = new Blob([buildOpml()], { type: "text/x-opml;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = `flatnas-rss-${new Date().toISOString().slice(0, 10)}.opml`;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 2000);
  importFeedback.value = { type: "success", text: `已导出 ${rssFeeds.value.length} 个订阅源。` };
};

const triggerOpmlImport = () => {
  opmlInputRef.value?.click();
};

const handleOpmlFile = async (event: Event) => {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  try {
    const text = await file.text();
    const doc = new DOMParser().parseFromString(text, "text/xml");
    if (doc.querySelector("parsererror")) throw new Error("OPML 解析失败，请确认文件格式");
    const outlines = Array.from(doc.querySelectorAll("outline"));
    ensureArrays();
    const nextFeeds = [...rssFeeds.value];
    const byUrl = new Map(nextFeeds.map((feed) => [normalizeUrl(feed.url), feed]));
    let created = 0;
    let skipped = 0;
    for (const outline of outlines) {
      const url = normalizeUrl(outline.getAttribute("xmlUrl") || "");
      if (!url) continue;
      if (byUrl.has(url)) {
        skipped += 1;
        continue;
      }
      const parentCategory =
        outline.parentElement?.getAttribute("text") || outline.parentElement?.getAttribute("title") || "";
      const category = normalizeText(outline.getAttribute("category") || parentCategory);
      const title = normalizeText(outline.getAttribute("title") || outline.getAttribute("text") || "");
      const feed: RssFeed = {
        id: createId("rss"),
        title: title || buildFallbackTitle(url),
        url,
        category,
        tags: [],
        enable: importEnable.value,
        isPublic: importPublic.value,
      };
      sanitizeFeed(feed);
      nextFeeds.push(feed);
      byUrl.set(url, feed);
      created += 1;
    }
    if (created > 0) {
      store.rssFeeds = nextFeeds;
      persist();
    }
    importFeedback.value = {
      type: created > 0 ? "success" : "info",
      text: `OPML 导入完成：新增 ${created} 个，跳过 ${skipped} 个已存在。`,
    };
  } catch (error) {
    importFeedback.value = { type: "error", text: error instanceof Error ? error.message : "OPML 导入失败" };
  }
};

// ---------- 订阅源健康状态（v2） ----------
interface FeedHealth {
  url: string;
  hasCache: boolean;
  fresh: boolean;
  sourceStatus: string;
  itemCount: number;
  lastFetched: number;
  retryAfter: number;
}

const feedHealth = ref<Record<string, FeedHealth>>({});
const healthLoading = ref(false);
const healthCheckedAt = ref(0);
const probingId = ref("");
const probingAll = ref(false);
const probeProgress = ref({ done: 0, total: 0 });
const feedQuery = ref("");
const feedCategory = ref("");
const feedPage = ref(1);
const FEED_PAGE_SIZE = 10;

const filteredFeeds = computed(() => {
  const query = feedQuery.value.trim().toLowerCase();
  return rssFeeds.value.filter((feed) => {
    const matchesQuery =
      !query || feed.title.toLowerCase().includes(query) || feed.url.toLowerCase().includes(query);
    const matchesCategory = !feedCategory.value || (feed.category || "").trim() === feedCategory.value;
    return matchesQuery && matchesCategory;
  });
});

const feedPageCount = computed(() => Math.max(1, Math.ceil(filteredFeeds.value.length / FEED_PAGE_SIZE)));
const pagedFeeds = computed(() =>
  filteredFeeds.value.slice((feedPage.value - 1) * FEED_PAGE_SIZE, feedPage.value * FEED_PAGE_SIZE),
);

const issueCount = computed(
  () =>
    rssFeeds.value.filter((feed) => {
      const health = feedHealth.value[feed.id];
      if (!health) return false;
      return health.retryAfter > 0 || health.sourceStatus === "error";
    }).length,
);

const chunkList = <T,>(items: T[], size: number): T[][] => {
  const groups: T[][] = [];
  for (let index = 0; index < items.length; index += size) {
    groups.push(items.slice(index, index + size));
  }
  return groups;
};

const healthLabel = (feed: RssFeed): { text: string; tone: "ok" | "warn" | "error" | "muted" } => {
  const health = feedHealth.value[feed.id];
  if (!health) return { text: "未检测", tone: "muted" };
  if (health.retryAfter > 0) return { text: `失败 · ${health.retryAfter}s 后重试`, tone: "error" };
  if (health.sourceStatus === "error") return { text: "抓取异常", tone: "error" };
  if (health.hasCache && health.fresh) return { text: `正常 · ${health.itemCount} 条`, tone: "ok" };
  if (health.hasCache) return { text: `缓存 · ${health.itemCount} 条`, tone: "muted" };
  return { text: "未抓取", tone: "muted" };
};

const healthClass = (tone: "ok" | "warn" | "error" | "muted") => {
  switch (tone) {
    case "ok":
      return "bg-green-50 text-green-600";
    case "error":
      return "bg-red-50 text-red-600";
    case "warn":
      return "bg-amber-50 text-amber-600";
    default:
      return "bg-gray-100 text-gray-500";
  }
};

// 只读缓存与退避状态，不发任何网络请求
const loadHealth = async (feeds: RssFeed[] = rssFeeds.value) => {
  if (!feeds.length) {
    feedHealth.value = {};
    return;
  }
  healthLoading.value = true;
  try {
    const next = { ...feedHealth.value };
    for (const group of chunkList(feeds, 96)) {
      const urls = group.map((feed) => feed.url).join(",");
      const res = await fetch(`/api/rss/status?urls=${encodeURIComponent(urls)}`, { cache: "no-store" });
      if (!res.ok) continue;
      const payload = (await res.json()) as { success?: boolean; data?: { feeds?: FeedHealth[] } };
      for (const item of payload.data?.feeds || []) {
        const feed = group.find((candidate) => candidate.url === item.url);
        if (feed) next[feed.id] = item;
      }
    }
    feedHealth.value = next;
    healthCheckedAt.value = Date.now();
  } catch (error) {
    console.warn("[RSS] 读取订阅源状态失败", error);
  } finally {
    healthLoading.value = false;
  }
};

// 真正请求一遍：批量接口逐源隔离并发 4，失败源会自动进入退避
const probeFeeds = async (feeds: RssFeed[]) => {
  if (!feeds.length) return;
  probeProgress.value = { done: 0, total: feeds.length };
  for (const group of chunkList(feeds, 24)) {
    const urls = group.map((feed) => feed.url).join(",");
    try {
      await fetch(`/api/rss/batch?urls=${encodeURIComponent(urls)}&force=1`, { cache: "no-store" });
    } catch {
      // 单个分组失败不影响其他分组
    }
    probeProgress.value = {
      done: Math.min(feeds.length, probeProgress.value.done + group.length),
      total: feeds.length,
    };
  }
  await loadHealth(feeds);
};

const probeAll = async () => {
  if (probingAll.value) return;
  const targets = rssFeeds.value.filter((feed) => feed.enable);
  if (!targets.length) return;
  probingAll.value = true;
  try {
    await probeFeeds(targets);
  } finally {
    probingAll.value = false;
  }
};

const probeOne = async (feed: RssFeed) => {
  if (probingId.value) return;
  probingId.value = feed.id;
  try {
    await fetch(`/api/rss?url=${encodeURIComponent(feed.url)}&force=1`, { cache: "no-store" });
  } catch {
    // 失败信息由状态接口体现
  } finally {
    probingId.value = "";
    await loadHealth([feed]);
  }
};

watch([feedQuery, feedCategory], () => {
  feedPage.value = 1;
});

watch(
  () => rssFeeds.value.length,
  () => {
    if (feedPage.value > feedPageCount.value) feedPage.value = feedPageCount.value;
  },
);

onMounted(() => {
  if (typeof window === "undefined") {
    return;
  }
  const saved = window.localStorage.getItem(RSS_COLLAPSED_STORAGE_KEY);
  if (saved === "true" || saved === "false") {
    rssCollapsed.value = saved === "true";
  }
  void loadHealth();
});

watch(rssCollapsed, (value) => {
  if (typeof window === "undefined") {
    return;
  }
  window.localStorage.setItem(RSS_COLLAPSED_STORAGE_KEY, String(value));
});
</script>

<template>
  <div class="space-y-6">
    <div v-if="!props.embedded" class="flex flex-wrap items-center justify-between gap-3 border-l-4 border-orange-500 pl-3">
      <div>
        <h4 class="text-lg font-bold text-gray-800">RSS 订阅管理</h4>
        <p class="mt-1 text-xs text-gray-400">支持批量导入、列表编辑、删除和云端同步。</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <span
          class="flex items-center gap-1 rounded-full border border-green-100 bg-green-50 px-2 py-1 text-[10px] text-green-600"
        >
          <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-green-500"></span>
          云端同步已开启
        </span>
        <button
          class="rounded-lg border border-gray-200 px-3 py-1.5 text-xs font-medium text-gray-600 hover:bg-gray-50"
          @click="rssCollapsed = !rssCollapsed"
        >
          {{ rssCollapsed ? "展开" : "收起" }}
        </button>
      </div>
    </div>

    <div v-show="props.embedded || !rssCollapsed" class="space-y-6">
      <section
        v-if="rssWidget"
        class="flex flex-col gap-4 rounded-xl border border-gray-100 bg-gray-50 p-4 md:flex-row md:items-center md:justify-between"
      >
        <div class="flex items-center gap-4">
          <div class="flex h-10 w-10 items-center justify-center rounded-full bg-white text-xl shadow-sm">📡</div>
          <div>
            <h5 class="font-bold text-gray-700">RSS 阅读器组件</h5>
            <p class="text-xs text-gray-400">桌面组件总开关</p>
          </div>
        </div>
        <div class="flex items-center gap-6">
          <label class="flex cursor-pointer items-center gap-2 text-xs font-medium text-gray-500">
            <input
              v-model="rssWidget.isPublic"
              type="checkbox"
              class="accent-blue-500"
              @change="toggleWidgetDirty"
            />
            公开
          </label>
          <label class="flex cursor-pointer items-center gap-2 text-xs font-medium text-gray-500">
            <input
              v-model="rssWidget.enable"
              type="checkbox"
              class="accent-green-500"
              @change="toggleWidgetDirty"
            />
            启用
          </label>
        </div>
      </section>

      <section class="rounded-xl border border-gray-200 bg-white p-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h5 class="text-sm font-bold text-gray-800">站内阅读</h5>
            <p class="mt-1 text-xs text-gray-400">
              开启后点击条目会在站内弹层里直接阅读正文；关闭则维持新标签页打开。
            </p>
          </div>
          <label class="flex cursor-pointer items-center gap-2 text-xs font-medium text-gray-600">
            <input v-model="openInApp" type="checkbox" class="accent-orange-500" />
            站内打开
          </label>
        </div>

        <div class="mt-4 flex flex-wrap items-center gap-2 border-t border-gray-100 pt-4">
          <div class="mr-auto">
            <h5 class="text-sm font-bold text-gray-800">OPML 导入 / 导出</h5>
            <p class="mt-1 text-xs text-gray-400">
              与其他 RSS 阅读器互换订阅列表，分类会保留为 OPML 分组，导入时按地址去重。
            </p>
          </div>
          <input
            ref="opmlInputRef"
            type="file"
            accept=".opml,.xml,text/xml,application/xml"
            class="hidden"
            @change="handleOpmlFile"
          />
          <button
            class="rounded-lg border border-gray-200 px-3 py-2 text-sm text-gray-600 hover:bg-gray-50"
            @click="triggerOpmlImport"
          >
            导入 OPML
          </button>
          <button
            class="rounded-lg bg-gray-900 px-4 py-2 text-sm font-bold text-white hover:bg-black disabled:cursor-not-allowed disabled:opacity-60"
            :disabled="!rssFeeds.length"
            @click="exportOpml"
          >
            导出 OPML
          </button>
        </div>
      </section>

      <div class="grid grid-cols-1 gap-4 xl:grid-cols-[1.1fr_0.9fr]">
        <section class="space-y-4 rounded-xl border border-orange-100 bg-orange-50/80 p-4">
          <div class="flex items-center justify-between gap-3">
            <div>
              <h5 class="text-sm font-bold text-orange-800">快速新增</h5>
              <p class="mt-1 text-xs text-orange-700/70">适合补一两个订阅源，标题可留空自动生成。</p>
            </div>
            <span class="text-[11px] text-orange-700/70">共 {{ rssFeeds.length }} 个订阅源</span>
          </div>

          <div class="grid grid-cols-1 gap-3 md:grid-cols-3">
            <input
              v-model="quickFeed.title"
              class="w-full rounded-lg border border-orange-200 bg-white px-3 py-2 text-sm outline-none focus:border-orange-400"
              placeholder="标题（可选）"
            />
            <input
              v-model="quickFeed.url"
              class="w-full rounded-lg border border-orange-200 bg-white px-3 py-2 text-sm outline-none focus:border-orange-400 md:col-span-2"
              placeholder="RSS 地址，例如 https://example.com/feed"
              @keyup.enter="addSingleFeed"
            />
          </div>

          <div class="grid grid-cols-1 gap-3 md:grid-cols-[1fr_auto_auto_auto]">
            <input
              v-model="quickFeed.category"
              list="rss-categories"
              class="w-full rounded-lg border border-orange-200 bg-white px-3 py-2 text-sm outline-none focus:border-orange-400"
              placeholder="分类（可选）"
            />
            <label class="flex items-center gap-2 text-xs text-gray-600">
              <input v-model="quickFeed.enable" type="checkbox" class="accent-orange-500" />
              启用
            </label>
            <label class="flex items-center gap-2 text-xs text-gray-600">
              <input v-model="quickFeed.isPublic" type="checkbox" class="accent-blue-500" />
              公开
            </label>
            <button
              class="rounded-lg bg-orange-500 px-4 py-2 text-sm font-bold text-white hover:bg-orange-600"
              @click="addSingleFeed"
            >
              新增
            </button>
          </div>
        </section>

        <section class="space-y-4 rounded-xl border border-gray-200 bg-white p-4">
          <div>
            <h5 class="text-sm font-bold text-gray-800">批量导入</h5>
            <p class="mt-1 text-xs text-gray-400">
              支持每行一个 URL，或每行一条 `标题 URL`、`标题,URL`、`标题 | URL`。
            </p>
          </div>

          <textarea
            v-model="importText"
            class="min-h-[156px] w-full rounded-lg border border-gray-200 px-3 py-2 text-sm outline-none focus:border-orange-400"
            placeholder="示例：&#10;36氪 https://www.36kr.com/feed&#10;少数派,https://sspai.com/feed&#10;酷壳 | https://coolshell.cn/feed&#10;https://example.com/rss.xml"
          ></textarea>

          <div class="grid grid-cols-1 gap-3 md:grid-cols-[1fr_auto_auto]">
            <input
              v-model="importCategory"
              list="rss-categories"
              class="w-full rounded-lg border border-gray-200 px-3 py-2 text-sm outline-none focus:border-orange-400"
              placeholder="导入后统一归类到某个分类（可选）"
            />
            <label class="flex items-center gap-2 text-xs text-gray-600">
              <input v-model="importEnable" type="checkbox" class="accent-orange-500" />
              默认启用
            </label>
            <label class="flex items-center gap-2 text-xs text-gray-600">
              <input v-model="importPublic" type="checkbox" class="accent-blue-500" />
              默认公开
            </label>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-3">
            <div
              v-if="importFeedback"
              :class="
                importFeedback.type === 'error'
                  ? 'border-red-100 bg-red-50 text-red-600'
                  : importFeedback.type === 'success'
                    ? 'border-green-100 bg-green-50 text-green-600'
                    : 'border-blue-100 bg-blue-50 text-blue-600'
              "
              class="rounded-lg border px-3 py-2 text-xs"
            >
              {{ importFeedback.text }}
            </div>
            <div
              v-else-if="importFetchingTitles"
              class="rounded-lg border border-blue-100 bg-blue-50 px-3 py-2 text-xs text-blue-600"
            >
              正在抓取远端真实标题...
            </div>
            <div class="ml-auto flex items-center gap-2">
              <button
                class="rounded-lg border border-gray-200 px-3 py-2 text-sm text-gray-500 hover:bg-gray-50"
                @click="importText = ''"
              >
                清空
              </button>
              <button
                class="rounded-lg bg-gray-900 px-4 py-2 text-sm font-bold text-white hover:bg-black disabled:cursor-not-allowed disabled:opacity-60"
                :disabled="importFetchingTitles"
                @click="importFeeds"
              >
                {{ importFetchingTitles ? "抓取标题中..." : "导入订阅源" }}
              </button>
            </div>
          </div>
        </section>
      </div>

      <section class="space-y-3 rounded-xl border border-gray-200 bg-white p-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h5 class="text-sm font-bold text-gray-800">分类</h5>
            <p class="mt-1 text-xs text-gray-400">分类会作为订阅源的下拉候选项，可随时删除。</p>
          </div>
          <div class="flex w-full gap-2 md:w-auto">
            <input
              v-model="newCategoryName"
              class="min-w-[220px] flex-1 rounded-lg border border-gray-200 px-3 py-2 text-sm outline-none focus:border-orange-400"
              placeholder="新增分类"
              @keyup.enter="addCategory"
            />
            <button
              class="rounded-lg border border-orange-200 bg-orange-50 px-3 py-2 text-sm font-bold text-orange-600 hover:bg-orange-100"
              @click="addCategory"
            >
              添加分类
            </button>
          </div>
        </div>

        <div v-if="rssCategories.length > 0" class="flex flex-wrap gap-2">
          <span
            v-for="category in rssCategories"
            :key="category.id"
            class="inline-flex items-center gap-2 rounded-full border border-gray-200 bg-gray-50 px-3 py-1 text-xs text-gray-600"
          >
            {{ category.name }}
            <button class="text-red-500 hover:text-red-600" @click="removeCategory(category)">删除</button>
          </span>
        </div>
        <div
          v-else
          class="rounded-lg border border-dashed border-gray-200 px-4 py-5 text-center text-sm text-gray-400"
        >
          还没有分类，导入或新增时填写分类会自动补充到这里。
        </div>
      </section>

      <section class="space-y-3 rounded-xl border border-gray-200 bg-white p-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h5 class="text-sm font-bold text-gray-800">订阅源</h5>
            <p class="mt-1 text-xs text-gray-400">
              共 {{ rssFeeds.length }} 个 · 启用 {{ rssFeeds.filter((feed) => feed.enable).length }}
              <span v-if="issueCount" class="ml-1 font-medium text-red-500">· {{ issueCount }} 个抓取异常</span>
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <input
              v-model="feedQuery"
              class="w-full rounded-lg border border-gray-200 px-3 py-1.5 text-xs outline-none focus:border-orange-400 md:w-52"
              placeholder="搜索标题或地址"
            />
            <select
              v-model="feedCategory"
              class="rounded-lg border border-gray-200 bg-white px-2 py-1.5 text-xs text-gray-600 outline-none focus:border-orange-400"
            >
              <option value="">全部分类</option>
              <option v-for="category in rssCategories" :key="category.id" :value="category.name">
                {{ category.name }}
              </option>
            </select>
            <button
              class="rounded-lg border border-gray-200 px-3 py-1.5 text-xs font-medium text-gray-600 hover:bg-gray-50 disabled:opacity-60"
              :disabled="healthLoading"
              @click="loadHealth()"
            >
              {{ healthLoading ? "读取中…" : "刷新状态" }}
            </button>
            <button
              class="rounded-lg bg-gray-900 px-3 py-1.5 text-xs font-bold text-white hover:bg-black disabled:opacity-60"
              :disabled="probingAll || !rssFeeds.length"
              @click="probeAll"
            >
              {{ probingAll ? `检测中 ${probeProgress.done}/${probeProgress.total}` : "检测全部" }}
            </button>
          </div>
        </div>

        <div
          v-if="rssFeeds.length === 0"
          class="rounded-lg border border-dashed border-gray-200 px-4 py-8 text-center text-sm text-gray-400"
        >
          还没有订阅源，先在上方快速新增或批量导入。
        </div>

        <div v-else class="overflow-hidden rounded-lg border border-gray-200">
          <div
            class="grid grid-cols-[minmax(0,1.3fr)_minmax(0,1.5fr)_84px_112px_72px_64px] items-center gap-2 border-b border-gray-200 bg-gray-50 px-3 py-2 text-[11px] text-gray-400"
          >
            <span>标题</span>
            <span>地址</span>
            <span>分类</span>
            <span>状态</span>
            <span>开关</span>
            <span class="text-right">操作</span>
          </div>
          <div
            v-for="feed in pagedFeeds"
            :key="feed.id"
            class="grid grid-cols-[minmax(0,1.3fr)_minmax(0,1.5fr)_84px_112px_72px_64px] items-center gap-2 border-b border-gray-100 px-3 py-2 last:border-0"
          >
            <input
              v-model="feed.title"
              class="min-w-0 rounded-md border border-transparent px-1.5 py-1 text-xs font-medium text-gray-800 outline-none hover:border-gray-200 focus:border-orange-400"
              placeholder="标题"
              @blur="sanitizeFeed(feed); touchFeeds()"
            />
            <input
              v-model="feed.url"
              class="min-w-0 rounded-md border border-transparent px-1.5 py-1 text-xs text-gray-500 outline-none hover:border-gray-200 focus:border-orange-400"
              placeholder="RSS 地址"
              @blur="sanitizeFeed(feed); touchFeeds()"
            />
            <input
              v-model="feed.category"
              list="rss-categories"
              class="min-w-0 rounded-md border border-transparent px-1.5 py-1 text-xs text-gray-500 outline-none hover:border-gray-200 focus:border-orange-400"
              placeholder="分类"
              @blur="sanitizeFeed(feed); touchFeeds()"
            />
            <span
              class="inline-flex w-fit items-center gap-1 rounded-full px-1.5 py-0.5 text-[10.5px]"
              :class="healthClass(healthLabel(feed).tone)"
              :title="feedHealth[feed.id]?.sourceStatus === 'error' ? '最近一次抓取失败，可点“检测”重试' : ''"
            >
              <span class="h-1 w-1 rounded-full bg-current"></span>{{ healthLabel(feed).text }}
            </span>
            <span class="flex flex-col gap-0.5 text-[10px] text-gray-500">
              <label class="flex items-center gap-1">
                <input v-model="feed.enable" type="checkbox" class="accent-orange-500" @change="touchFeeds" />启用
              </label>
              <label class="flex items-center gap-1">
                <input v-model="feed.isPublic" type="checkbox" class="accent-blue-500" @change="touchFeeds" />公开
              </label>
            </span>
            <span class="flex flex-col items-end gap-1 text-[10.5px]">
              <button
                class="rounded-md border border-gray-200 px-1.5 py-0.5 text-gray-500 hover:bg-gray-50 disabled:opacity-40"
                :disabled="!!probingId"
                @click="probeOne(feed)"
              >
                {{ probingId === feed.id ? "检测中" : "检测" }}
              </button>
              <button class="text-red-500 hover:text-red-600" @click="deleteFeed(feed.id)">删除</button>
            </span>
          </div>
          <div class="flex flex-wrap items-center gap-2 px-3 py-2 text-[11px] text-gray-400">
            <span>每页 {{ FEED_PAGE_SIZE }} 条 · 共 {{ filteredFeeds.length }} 条</span>
            <span v-if="healthCheckedAt" class="text-gray-300">
              · 状态读取于 {{ new Date(healthCheckedAt).toLocaleTimeString() }}
            </span>
            <div class="ml-auto flex items-center gap-1">
              <button
                class="rounded-md border border-gray-200 px-2 py-0.5 text-gray-500 disabled:opacity-40"
                :disabled="feedPage <= 1"
                @click="feedPage -= 1"
              >
                上一页
              </button>
              <span class="px-1 tabular-nums text-gray-500">{{ feedPage }} / {{ feedPageCount }}</span>
              <button
                class="rounded-md border border-gray-200 px-2 py-0.5 text-gray-500 disabled:opacity-40"
                :disabled="feedPage >= feedPageCount"
                @click="feedPage += 1"
              >
                下一页
              </button>
            </div>
          </div>
        </div>
      </section>
    </div>

    <datalist id="rss-categories">
      <option v-for="category in rssCategories" :key="category.id" :value="category.name"></option>
    </datalist>
  </div>
</template>
