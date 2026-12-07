<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
const route = useRoute(),
  router = useRouter(),
  combined = route.path === "/ledger",
  page = ref(0),
  filter = ref("");
const props = defineProps<{
  tenant: string;
  tenantName: string;
  executor: "local" | "kubernetes";
  token: string;
}>();
type Execution = {
  task_id: string;
  name: string;
  attempt_no: number;
  state: string;
  gpu_count: number;
  priority: number;
  reason: string;
  created_at?: number;
  queued_at?: number;
  reserved_at?: number;
  started_at?: number;
  finished_at?: number;
  cpu_m?: number;
  memory_mib?: number;
  exit_code?: number;
  result: number | null;
  executor?: string;
  job_name?: string;
  pod_name?: string;
  node_name?: string;
  result_payload?: Record<string, unknown>;
  result_status?: string;
  result_error?: string;
  observed_at?: number;
};
const names: Record<string, string> = {
  Queued: "排队中",
  Dispatching: "分发中",
  Running: "运行中",
  Pending: "等待集群",
  Succeeded: "已完成",
  Failed: "失败",
  Cancelled: "已取消",
};
type LogView = { text: string; reason: string; observed_at: number | null };
const logNumber = ref(0),
  logView = ref<LogView>();
async function selectLog(n: number) {
  logNumber.value = n;
  logView.value = undefined;
  try {
    await refresh();
  } catch (e) {
    if (alive) error.value = String(e);
  }
}
const reads = new AbortController();
const loaded = ref(false);
const rows = ref<Execution[]>([]),
  history = ref<Execution[]>([]),
  detail = ref(String(route.params.id ?? "")),
  error = ref(""),
  busy = ref(false);
const input = reactive({
  name: "",
  parameters: { n: 1000000, duration_seconds: 8, fail_first: false },
  gpu_count: combined ? 1 : 0,
  cpu_m: 500,
  memory_mib: 512,
  priority: 1,
});
const base = computed(
  () => "/api/tenants/" + encodeURIComponent(props.tenant) + "/tasks",
);
let timer: ReturnType<typeof setTimeout>,
  alive = true,
  revision = 0,
  lastBody = "",
  key = "";
async function api(path: string, body?: object, idempotencyKey?: string) {
  const res = await fetch(base.value + path, {
    method: body ? "POST" : "GET",
    signal: body ? undefined : reads.signal,
    headers: {
      Authorization: "Bearer " + props.token,
      ...(body ? { "Content-Type": "application/json" } : {}),
      ...(idempotencyKey ? { "Idempotency-Key": idempotencyKey } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  });
  if (res.status === 204) return;
  const data = await res.json();
  if (!res.ok) throw new Error(data.message);
  return data;
}
async function refresh() {
  const ticket = ++revision,
    id = detail.value;
  const n = logNumber.value;
  const [list, attempts, logs] = await Promise.all([
    combined || route.path === "/tasks"
      ? api("?limit=50&offset=" + 50 * page.value + "&state=" + filter.value)
      : Promise.resolve([]),
    id ? api("/" + id) : Promise.resolve([]),
    id && n
      ? api("/" + id + "/attempts/" + n + "/logs")
      : Promise.resolve(undefined),
  ]);
  if (alive && ticket === revision) {
    loaded.value = true;
    rows.value = list;
    history.value = attempts;
    logView.value = logs;
  }
}
async function pollOnce() {
  try {
    await refresh();
  } catch (e) {
    if (alive) error.value = String(e);
  }
}
async function poll() {
  try {
    await refresh();
  } catch (e) {
    if (alive) error.value = String(e);
  } finally {
    if (alive) timer = setTimeout(poll, 2000);
  }
}
onMounted(() => {
  if (route.path !== "/tasks/new") void poll();
});
onUnmounted(() => {
  alive = false;
  reads.abort();
  clearTimeout(timer);
});
async function send(row?: Execution) {
  busy.value = true;
  error.value = "";
  try {
    if (row) {
      const action = row.state === "Failed" ? "retry" : "cancel";
      await api("/" + row.task_id + "/" + action, {
        attempt_no: row.attempt_no,
      });
    } else {
      const body = JSON.stringify(input);
      if (body !== lastBody || !key) {
        key = crypto.randomUUID();
        lastBody = body;
      }
      const data = await api("", input, key);
      key = "";
      input.name = "";
      if (!combined) {
        if (alive) await router.push("/tasks/" + data.task_id);
        return;
      }
      detail.value = data.task_id;
      history.value = [];
      logNumber.value = 0;
      logView.value = undefined;
    }
    await refresh();
  } catch (e) {
    error.value = String(e);
  } finally {
    busy.value = false;
  }
}
async function show(id: string) {
  if (!combined) {
    await router.push("/tasks/" + id);
    return;
  }
  detail.value = id;
  logNumber.value = 0;
  logView.value = undefined;
  history.value = [];
  try {
    await refresh();
  } catch (e) {
    error.value = String(e);
  }
}
</script>
<template>
  <section
    v-if="combined || route.path === '/tasks/new'"
    class="card form-panel"
  >
    <h2>提交在线任务</h2>
    <p class="hint">
      {{
        executor === "kubernetes"
          ? "Kubernetes Job 在租户命名空间执行点积，按请求量分配 CPU 和内存。"
          : "本机 CPU 执行全 1 向量点积，CPU 和内存请求留作集群调度参数。"
      }}
    </p>
    <form @submit.prevent="send()">
      <label
        >计算模板<select aria-label="计算模板">
          <option>CPU · 全一向量点积</option>
        </select></label
      >
      <label
        >任务名称<input v-model.trim="input.name" required maxlength="80"
      /></label>
      <div class="form-grid">
        <label
          >计算规模 N<input
            v-model.number="input.parameters.n"
            type="number"
            min="1"
            max="10000000"
            required
        /></label>
        <label
          >模拟 GPU 槽位<input
            v-model.number="input.gpu_count"
            type="number"
            min="0"
            required
        /></label>
        <label
          >运行等待（秒）<input
            v-model.number="input.parameters.duration_seconds"
            type="number"
            min="0"
            max="3600"
            required
        /></label>
        <label
          >优先级<select v-model.number="input.priority">
            <option :value="2">高</option>
            <option :value="1">普通</option>
            <option :value="0">低</option>
          </select></label
        >
        <label
          >CPU（mCPU）<input
            v-model.number="input.cpu_m"
            type="number"
            min="1"
            required /></label
        ><label
          >内存（MiB）<input
            v-model.number="input.memory_mib"
            type="number"
            min="1"
            required
        /></label>
      </div>
      <label
        >首次执行<select v-model="input.parameters.fail_first">
          <option :value="false">正常完成</option>
          <option :value="true">模拟失败以验证重试</option>
        </select></label
      ><button class="primary" :disabled="busy">提交在线任务</button>
    </form>
  </section>
  <p v-if="error" role="alert">{{ error }}</p>
  <section v-if="combined || route.path === '/tasks'" class="card detail">
    <h2>{{ tenantName }} · 任务列表</h2>
    <label
      >状态筛选
      <select
        v-model="filter"
        @change="
          page = 0;
          void pollOnce();
        "
      >
        <option value="">全部状态</option>
        <option v-for="(label, key) in names" :value="key">{{ label }}</option>
      </select></label
    >
    <div class="table-scroll">
      <table>
        <thead>
          <tr>
            <th>任务名称</th>
            <th>状态</th>
            <th>槽位</th>
            <th>优先级</th>
            <th>提交时间</th>
            <th>结果 / 原因</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in rows" :key="r.task_id">
            <td>
              <button class="link-button" @click="show(r.task_id)">
                {{ r.name }}
              </button>
            </td>
            <td>{{ names[r.state] || r.state }}</td>
            <td>{{ r.gpu_count }}</td>
            <td>{{ ["低", "普通", "高"][r.priority] }}</td>
            <td>
              {{ r.created_at ? new Date(r.created_at).toLocaleString() : "—" }}
            </td>
            <td>{{ r.result ?? (r.reason || "—") }}</td>
            <td>
              <button
                v-if="['Failed', 'Queued'].includes(r.state)"
                :disabled="busy"
                @click="send(r)"
              >
                {{ r.state === "Failed" ? "重试" : "取消" }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-if="!loaded && !error" class="empty" role="status">
        正在加载{{ tenantName }}的任务…
      </p>
      <p v-else-if="loaded && !rows.length" class="empty">
        {{ filter || page ? "本页没有匹配的任务" : "当前租户尚无任务" }}
      </p>
    </div>
    <div class="pager">
      <button
        :disabled="page === 0"
        @click="
          page--;
          void pollOnce();
        "
      >
        上一页</button
      >第 {{ page + 1 }} 页<button
        :disabled="rows.length < 50"
        @click="
          page++;
          void pollOnce();
        "
      >
        下一页
      </button>
    </div>
  </section>
  <section v-if="history.length" class="card detail">
    <h2>执行历史 · {{ history[0].name }}</h2>
    <div v-for="r in history" :key="r.attempt_no">
      <p>
        第 {{ r.attempt_no }} 次 · {{ names[r.state] || r.state }} ·
        {{ r.result ?? (r.reason || "—") }}
      </p>
      <p>
        任务 ID {{ r.task_id }} · {{ r.cpu_m }} mCPU / {{ r.memory_mib }} MiB ·
        {{ r.gpu_count === 0 ? "CPU" : "模拟 GPU · " + r.gpu_count + " 槽" }} ·
        {{ ["低", "普通", "高"][r.priority] }}优先级
      </p>
      <p
        v-for="(at, label) in {
          提交: r.created_at,
          入队: r.queued_at,
          预留: r.reserved_at,
          运行: r.started_at,
          终态: r.finished_at,
        }"
      >
        <template v-if="at"
          >{{ label }} · {{ new Date(at).toLocaleString() }}</template
        >
      </p>
      <details v-if="r.result_payload">
        <summary>计算结果 JSON</summary>
        <pre>{{ JSON.stringify(r.result_payload, null, 2) }}</pre>
      </details>
      <p v-if="r.exit_code != null">退出码 {{ r.exit_code }}</p>
      <button
        v-if="
          !combined &&
          r === history.at(-1) &&
          ['Failed', 'Queued'].includes(r.state)
        "
        :disabled="busy"
        @click="send(r)"
      >
        {{ r.state === "Failed" ? "重试" : "取消" }}
      </button>
      <template v-if="r.executor === 'kubernetes'">
        <p>
          Job {{ r.job_name || "待确认" }} · Pod {{ r.pod_name || "待创建" }} ·
          节点 {{ r.node_name || "待调度" }}
        </p>
        <p v-if="r.observed_at">
          最近观测 {{ new Date(r.observed_at).toLocaleString() }}
        </p>
        <p v-if="r.result_error">结果采集：{{ r.result_error }}</p>
        <button @click="selectLog(r.attempt_no)">
          查看第 {{ r.attempt_no }} 次日志
        </button>
        <template v-if="logNumber === r.attempt_no && logView"
          ><p v-if="logView.reason">{{ logView.reason }}</p>
          <pre v-if="logView.text">{{ logView.text }}</pre>
        </template>
      </template>
    </div>
  </section>
</template>
