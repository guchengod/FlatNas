<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";

const props = defineProps<{
  url: string;
  title: string;
  site?: string;
  feedTitle?: string;
}>();

const emit = defineEmits<{ (event: "close"): void }>();

interface ArticlePayload {
  url: string;
  title: string;
  site: string;
  excerpt: string;
  html: string;
  chars: number;
}

interface ArticleResponse {
  success?: boolean;
  error?: string;
  data?: ArticlePayload;
}

const loading = ref(true);
const error = ref("");
const article = ref<ArticlePayload | null>(null);
const readingSeconds = ref(0);

const close = () => emit("close");

const onKeydown = (event: KeyboardEvent) => {
  if (event.key === "Escape") {
    event.stopPropagation();
    close();
  }
};

const loadArticle = async (force = false) => {
  loading.value = true;
  error.value = "";
  try {
    const res = await fetch(`/api/rss/article?url=${encodeURIComponent(props.url)}${force ? "&force=1" : ""}`, {
      cache: "no-store",
    });
    const payload = (await res.json()) as ArticleResponse;
    if (!res.ok || !payload.success || !payload.data) {
      throw new Error(payload.error || `HTTP ${res.status}`);
    }
    article.value = payload.data;
    readingSeconds.value = Math.max(60, Math.round((payload.data.chars / 400) * 60));
  } catch (e) {
    error.value = e instanceof Error ? e.message : "正文加载失败";
  } finally {
    loading.value = false;
  }
};

const openInBrowser = () => {
  window.open(props.url, "_blank", "noopener,noreferrer");
};

onMounted(() => {
  document.body.style.overflow = "hidden";
  window.addEventListener("keydown", onKeydown);
  void loadArticle();
});

onUnmounted(() => {
  document.body.style.overflow = "";
  window.removeEventListener("keydown", onKeydown);
});
</script>

<template>
  <Teleport to="body">
    <div class="fixed inset-0 z-[220] flex items-center justify-center p-3 md:p-6" role="dialog" aria-modal="true">
      <div class="absolute inset-0 bg-black/60 backdrop-blur-sm" @click="close"></div>

      <div
        class="relative flex max-h-[92vh] w-full max-w-3xl flex-col overflow-hidden rounded-2xl border border-white/10 bg-[#14161b]/95 text-white shadow-2xl"
      >
        <header class="flex items-start gap-3 border-b border-white/10 px-4 py-3 md:px-5">
          <div class="min-w-0 flex-1">
            <p class="truncate text-[11px] text-white/50">
              {{ article?.site || props.site || feedTitle || "" }}
            </p>
            <h3 class="mt-1 line-clamp-2 text-base font-semibold leading-snug md:text-lg">
              {{ article?.title || props.title }}
            </h3>
          </div>
          <button
            class="shrink-0 rounded-lg p-1.5 text-white/60 transition-colors hover:bg-white/10 hover:text-white"
            aria-label="关闭"
            @click="close"
          >
            <svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M6 6l12 12M18 6L6 18" stroke-linecap="round" />
            </svg>
          </button>
        </header>

        <div class="min-h-0 flex-1 overflow-y-auto px-4 py-4 md:px-6">
          <div v-if="loading" class="space-y-3" aria-busy="true">
            <div class="h-3 w-4/5 animate-pulse rounded bg-white/10"></div>
            <div class="h-3 w-full animate-pulse rounded bg-white/10"></div>
            <div class="h-3 w-11/12 animate-pulse rounded bg-white/10"></div>
            <div class="h-3 w-3/5 animate-pulse rounded bg-white/10"></div>
            <div class="h-3 w-full animate-pulse rounded bg-white/10"></div>
          </div>

          <div v-else-if="error" class="flex flex-col items-center gap-3 py-10 text-center">
            <p class="text-sm text-white/70">正文抓取失败：{{ error }}</p>
            <p class="text-xs text-white/40">部分站点禁止抓取，可以直接在浏览器中打开原文。</p>
            <div class="flex gap-2">
              <button
                class="rounded-lg border border-white/15 px-3 py-1.5 text-xs text-white/80 hover:bg-white/10"
                @click="loadArticle(true)"
              >
                重试
              </button>
              <button
                class="rounded-lg bg-orange-500 px-3 py-1.5 text-xs font-semibold text-white hover:bg-orange-600"
                @click="openInBrowser"
              >
                在浏览器打开
              </button>
            </div>
          </div>

          <article v-else-if="article" class="rss-reader">
            <p v-if="article.excerpt" class="mb-4 border-l-2 border-orange-400/60 pl-3 text-sm leading-relaxed text-white/60">
              {{ article.excerpt }}
            </p>
            <!-- 正文由后端 /api/rss/article 白名单清洗后返回 -->
            <div v-html="article.html"></div>
          </article>
        </div>

        <footer class="flex items-center gap-3 border-t border-white/10 px-4 py-2.5 text-[11px] text-white/45 md:px-5">
          <span v-if="article" class="tabular-nums">{{ article.chars }} 字 · 约 {{ Math.ceil(readingSeconds / 60) }} 分钟</span>
          <span v-else class="truncate">{{ props.url }}</span>
          <button class="ml-auto text-white/70 underline-offset-2 hover:text-white hover:underline" @click="openInBrowser">
            在浏览器打开
          </button>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.rss-reader :deep(p) {
  margin: 0 0 0.85em;
  font-size: 14px;
  line-height: 1.75;
  color: rgba(255, 255, 255, 0.82);
}
.rss-reader :deep(h1),
.rss-reader :deep(h2),
.rss-reader :deep(h3),
.rss-reader :deep(h4) {
  margin: 1.2em 0 0.5em;
  font-weight: 600;
  line-height: 1.35;
  color: #fff;
}
.rss-reader :deep(h1) { font-size: 17px; }
.rss-reader :deep(h2) { font-size: 16px; }
.rss-reader :deep(h3),
.rss-reader :deep(h4) { font-size: 14.5px; }
.rss-reader :deep(a) {
  color: #ffb08a;
  text-decoration: underline;
  text-underline-offset: 2px;
}
.rss-reader :deep(img) {
  display: block;
  max-width: 100%;
  height: auto;
  margin: 0.8em auto;
  border-radius: 10px;
}
.rss-reader :deep(ul),
.rss-reader :deep(ol) {
  margin: 0 0 0.9em;
  padding-left: 1.25em;
  font-size: 14px;
  line-height: 1.75;
  color: rgba(255, 255, 255, 0.82);
}
.rss-reader :deep(li) { margin-bottom: 0.3em; }
.rss-reader :deep(blockquote) {
  margin: 0 0 0.9em;
  padding: 0.4em 0 0.4em 0.9em;
  border-left: 2px solid rgba(255, 255, 255, 0.2);
  color: rgba(255, 255, 255, 0.65);
  font-size: 14px;
}
.rss-reader :deep(pre) {
  overflow-x: auto;
  margin: 0 0 0.9em;
  padding: 10px 12px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.06);
  font-size: 12.5px;
  line-height: 1.6;
}
.rss-reader :deep(code) {
  font-size: 12.5px;
}
.rss-reader :deep(hr) {
  margin: 1.2em 0;
  border: 0;
  border-top: 1px solid rgba(255, 255, 255, 0.12);
}
.rss-reader :deep(table) {
  width: 100%;
  margin: 0 0 0.9em;
  border-collapse: collapse;
  font-size: 13px;
}
.rss-reader :deep(td),
.rss-reader :deep(th) {
  border: 1px solid rgba(255, 255, 255, 0.12);
  padding: 6px 8px;
}
.rss-reader :deep(figcaption) {
  margin-top: 0.4em;
  font-size: 11.5px;
  color: rgba(255, 255, 255, 0.45);
  text-align: center;
}
</style>
