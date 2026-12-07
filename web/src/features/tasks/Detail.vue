<script setup lang="ts">
import { ref, computed } from "vue";
import { useRoute } from "vue-router";
import { ArrowLeft } from "lucide-vue-next";
import {
  tasks,
  tenant,
  act,
  active,
  status,
  fmt,
  available,
} from "../../api/mock";
import Badge from "../../components/Badge.vue";
const route = useRoute(),
  task = computed(() => tasks.value.find((t) => t.id === route.params.id)),
  selected = ref((task.value?.attempts.length || 1) - 1),
  attempt = computed(() => task.value?.attempts[selected.value]);
function retry() {
  if (task.value) {
    act(task.value, "retry");
    selected.value = task.value.attempts.length - 1;
  }
}
</script>
<template>
  <router-link class="back" to="/demo/tasks"
    ><ArrowLeft :size="15" />任务列表</router-link
  ><template v-if="task && attempt"
    ><div class="page-head">
      <div>
        <h1>{{ task.name }}</h1>
        <p>{{ task.id }} · {{ tenant.name }} · 提交于 {{ fmt(task.at) }}</p>
      </div>
      <Badge :value="status(task)" />
    </div>
    <section class="card detail">
      <div class="section-head">
        <h2>执行详情</h2>
        <select aria-label="选择执行记录" v-model="selected">
          <option v-for="(_, i) in task.attempts" :value="i">
            第 {{ i + 1 }} 次执行
          </option>
        </select>
      </div>
      <div class="facts">
        <div
          v-for="(v, k) in {
            执行状态: attempt.state,
            '模拟 GPU': task.slots + ' 槽',
            'CPU / 内存': task.cpu + ' mCPU / ' + task.memory + ' MiB',
            计算规模: task.n.toLocaleString(),
            优先级: task.priority,
            执行时间: fmt(attempt.at),
            'Job / Pod': ['排队中', '已取消'].includes(attempt.state)
              ? '尚未创建'
              : task.id.toLowerCase() + '-' + (selected + 1) + ' / pod-01',
            节点: ['运行中', '已完成', '失败'].includes(attempt.state)
              ? 'cpu-node-01'
              : '等待分配',
            结果: attempt.state === '已完成' ? task.n.toLocaleString() : '—',
          }"
        >
          <small>{{ k }}</small
          ><b>{{ v }}</b>
        </div>
      </div>
      <p class="hint">
        {{
          attempt.state === "排队中"
            ? "等待槽位：需要 " +
              task.slots +
              " 槽，当前可用 " +
              available +
              " 槽。"
            : attempt.state === "等待集群"
              ? "Pod Pending：等待匹配的 CPU 节点。"
              : attempt.state === "失败"
                ? "容器退出码 1，可手动重试。"
                : "执行环境：CPU · GPU 模式：模拟"
        }}
      </p>
      <div class="actions" v-if="selected === task.attempts.length - 1">
        <button
          v-if="active(task)"
          class="secondary"
          @click="act(task, 'finish')"
        >
          模拟完成执行</button
        ><button v-if="status(task) === '失败'" class="primary" @click="retry">
          重新执行</button
        ><button
          v-if="status(task) === '排队中'"
          class="secondary"
          @click="act(task, 'cancel')"
        >
          取消排队
        </button>
      </div>
    </section>
    <section class="card detail">
      <h2>执行日志</h2>
      <pre>{{
        ["已取消", "排队中", "等待集群"].includes(attempt.state)
          ? "暂无容器日志"
          : "execution_backend=cpu  gpu_mode=simulated\nN=" +
            task.n +
            "  requested_slots=" +
            task.slots +
            "\n" +
            (attempt.state === "已完成"
              ? "result=" + task.n
              : attempt.state === "失败"
                ? "error: simulated failure (exit 1)"
                : "status=running")
      }}</pre>
    </section></template
  >
  <p v-else class="empty">当前租户中未找到该任务。</p>
</template>
