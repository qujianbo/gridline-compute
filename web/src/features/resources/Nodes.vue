<script setup lang="ts">
import { ref, onMounted } from "vue";
const p = defineProps<{ token: string }>(),
  data = ref<{
    source: string;
    observed_at: number;
    nodes: {
      name: string;
      ready: boolean;
      cpu_m: number;
      memory_mib: number;
    }[];
  }>(),
  error = ref("");
async function refresh() {
  try {
    const r = await fetch("/api/cluster/nodes", {
      headers: { Authorization: "Bearer " + p.token },
    });
    if (!r.ok) throw Error("节点读取失败");
    data.value = await r.json();
    error.value = "";
  } catch (e) {
    error.value = String(e);
  }
}
onMounted(refresh);
</script>
<template>
  <section class="card detail">
    <div class="section-head">
      <h2>集群节点</h2>
      <button @click="refresh">刷新节点</button>
    </div>
    <p v-if="error">{{ error }}</p>
    <template v-if="data"
      ><p>
        {{ data.source === "local" ? "本机 CPU 执行模式" : "Kubernetes API" }} ·
        {{ new Date(data.observed_at).toLocaleString() }}
      </p>
      <p v-for="n in data.nodes">
        {{ n.name }} · {{ n.ready ? "Ready" : "未就绪" }} · 可分配
        {{ n.cpu_m }} mCPU / {{ n.memory_mib }} MiB
      </p></template
    >
  </section>
</template>
