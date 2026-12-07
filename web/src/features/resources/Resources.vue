<script setup lang="ts">
import { ref, computed } from "vue";
import { ElInputNumber } from "element-plus";
import "element-plus/es/components/input-number/style/css";
import { db, used, scan } from "../../api/mock";
import { Server, CheckCircle2 } from "lucide-vue-next";
const free = computed(
  () => db.capacity - db.tenants.reduce((n, t) => n + t.held, 0),
);
const editing = ref(""),
  amount = ref(0),
  msg = ref("");
function edit(id: string, n: number) {
  editing.value = id;
  amount.value = n;
  msg.value = "";
}
function save() {
  if (!Number.isSafeInteger(amount.value) || amount.value < 0) {
    msg.value = "请输入非负整数";
    return;
  }
  if (editing.value === "cluster") {
    if (amount.value < db.capacity - free.value) {
      msg.value = "目标容量低于已分配额度，请先回收租户额度";
      return;
    }
    db.capacity = amount.value;
  } else {
    const t = db.tenants.find((t) => t.slug === editing.value)!;
    if (amount.value > t.held + free.value) {
      msg.value = "集群未分配余额不足";
      return;
    }
    t.target = amount.value;
    scan(t.slug);
  }
  editing.value = "";
  msg.value = "额度已更新";
}
</script>
<template>
  <div class="page-head">
    <div>
      <h1>集群资源</h1>
      <p>查看模拟节点、租户额度与可分配余额。</p>
    </div>
    <button class="primary" @click="edit('cluster', db.capacity)">
      调整集群容量
    </button>
  </div>
  <div class="metrics three">
    <div
      v-for="(v, k) in {
        集群总槽位: db.capacity,
        已分配槽位: db.capacity - free,
        未分配余额: free,
      }"
      class="card metric"
    >
      <span>{{ k }}</span
      ><strong>{{ v }} <small>槽</small></strong>
    </div>
  </div>
  <section class="card">
    <div class="section-head"><h2>租户额度分配</h2><router-link class="text-link" to="/ledger">连接在线账本</router-link></div>
    <div class="table-scroll">
      <table>
        <thead>
          <tr>
            <th>租户</th>
            <th>目标</th>
            <th>持有</th>
            <th>执行占用</th>
            <th>可用</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="t in db.tenants">
            <td>{{ t.name }}</td>
            <td>{{ t.target }}</td>
            <td>{{ t.held }}</td>
            <td>{{ used(t.slug) }}</td>
            <td>{{ Math.max(0, t.target - used(t.slug)) }}</td>
            <td>
              <button class="link-button" @click="edit(t.slug, t.target)">
                调整额度
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
  <form v-if="editing" class="card form-panel" @submit.prevent="save">
    <h2>
      {{
        editing === "cluster"
          ? "集群容量"
          : db.tenants.find((t) => t.slug === editing)?.name + " · 预分配额度"
      }}
    </h2>
    <label
      >目标槽位数<ElInputNumber
        v-model="amount"
        :min="0"
        :step="1"
        step-strictly
        aria-label="目标槽位数"
    /></label>
    <div class="actions">
      <button
        type="button"
        class="secondary"
        @click="
          editing = '';
          msg = '';
        "
      >
        取消</button
      ><button class="primary">保存</button>
    </div>
  </form>
  <p v-if="msg" role="status" class="hint">{{ msg }}</p>
  <section class="card detail">
    <h2>集群节点</h2>
    <div class="node">
      <Server /><b>cpu-node-01</b><span>8 vCPU · 16 GiB</span
      ><span class="healthy"><CheckCircle2 :size="15" /> Ready</span>
    </div>
  </section>
</template>
