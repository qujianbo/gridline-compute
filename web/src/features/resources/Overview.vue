<script setup lang="ts">
import { onMounted, onUnmounted, ref, computed } from "vue";
const p = defineProps<{ token: string; tenant: string; name: string }>();
type Counts = {
  states: Record<string, number>;
  days_utc: Record<string, number>;
};
const data = ref<Counts>(),
  quota = ref<{
    held_slots: number;
    used_slots: number;
    target_slots: number;
  }>(),
  error = ref("");
const abort = new AbortController();
let timer: ReturnType<typeof setTimeout>;
async function refresh() {
  try {
    const values = await Promise.all(
      ["overview", "resources"].map(async (path) => {
        const r = await fetch(
          "/api/tenants/" + encodeURIComponent(p.tenant) + "/" + path,
          {
            headers: { Authorization: "Bearer " + p.token },
            signal: abort.signal,
          },
        );
        if (!r.ok) throw Error("读取统计失败");
        return r.json();
      }),
    );
    data.value = values[0];
    quota.value = values[1];
    error.value = "";
  } catch (e) {
    if (!abort.signal.aborted) error.value = String(e);
  } finally {
    if (!abort.signal.aborted) timer = setTimeout(refresh, 5000);
  }
}
onMounted(refresh);
onUnmounted(() => {
  abort.abort();
  clearTimeout(timer);
});
const days = computed(() =>
  Array.from({ length: 7 }, (_, i) => {
    const date = new Date(Date.now() - (6 - i) * 86400000)
      .toISOString()
      .slice(0, 10);
    return { date: date.slice(5), count: data.value?.days_utc[date] ?? 0 };
  }),
);
</script>
<template>
  <p v-if="error" role="alert">{{ error }}</p>
  <template v-if="data && quota"
    ><div class="metrics">
      <article
        v-for="(n, label) in {
          任务总数: Object.values(data.states).reduce((a, b) => a + b, 0),
          运行中: data.states.Running ?? 0,
          排队中: data.states.Queued ?? 0,
          已完成: data.states.Succeeded ?? 0,
        }"
        class="card metric"
      >
        <span>{{ label }}</span
        ><strong>{{ n }}</strong>
      </article>
    </div>
    <div class="chart-grid">
      <section class="card chart-card">
        <div class="section-head"><h2>近七日提交量（UTC）</h2></div>
        <div class="bar-chart">
          <div class="plot">
            <div class="bars">
              <div
                v-for="d in days"
                class="bar-col"
                :title="d.date + '：' + d.count"
              >
                <b>{{ d.count }}</b>
                <div
                  class="bar"
                  :style="{
                    height:
                      (80 * d.count) /
                        Math.max(1, ...days.map((x) => x.count)) +
                      '%',
                  }"
                />
                <small>{{ d.date }}</small>
              </div>
            </div>
          </div>
        </div>
      </section>
      <section class="card detail">
        <h2>{{ name }} · 模拟 GPU</h2>
        <p>持有 {{ quota.held_slots }} 槽，使用中 {{ quota.used_slots }} 槽</p>
        <p>可用 {{ Math.max(0, quota.target_slots - quota.used_slots) }} 槽</p>
        <router-link class="text-link" to="/tasks">查看任务列表</router-link>
      </section>
    </div></template
  >
</template>
