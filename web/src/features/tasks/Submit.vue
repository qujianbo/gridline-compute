<script setup lang="ts">
import { reactive } from "vue";
import { useRouter } from "vue-router";
import { Cpu, ArrowLeft } from "lucide-vue-next";
import { submit, available } from "../../api/mock";
const router = useRouter(),
  form = reactive({
    name: "",
    n: 1000000,
    cpu: 500,
    memory: 512,
    slots: 1,
    priority: "普通",
  });
function save() {
  if (!form.name.trim()) return;
  router.push("/demo/tasks/" + submit({ ...form, name: form.name.trim() }));
}
</script>
<template>
  <router-link class="back" to="/demo/tasks"
    ><ArrowLeft :size="15" />任务列表</router-link
  >
  <div class="page-head">
    <div>
      <h1>提交任务</h1>
      <p>配置批计算参数并加入当前租户的任务队列。</p>
    </div>
  </div>
  <form class="card form-panel" @submit.prevent="save">
    <h2>任务配置</h2>
    <div class="template-info">
      <Cpu :size="20" />
      <div><b>批量数值计算</b><small>CPU 执行 · 全 1 向量点积</small></div>
    </div>
    <label
      >任务名称<input
        v-model.trim="form.name"
        required
        maxlength="80"
        placeholder="例如：向量点积验证"
    /></label>
    <div class="form-grid">
      <label
        >计算规模 N<input
          v-model.number="form.n"
          type="number"
          min="1"
          max="1000000000"
          required /></label
      ><label
        >优先级<select v-model="form.priority">
          <option v-for="p in ['高', '普通', '低']">{{ p }}</option>
        </select></label
      ><label
        >CPU（mCPU）<input
          v-model.number="form.cpu"
          type="number"
          min="1"
          required /></label
      ><label
        >内存（MiB）<input
          v-model.number="form.memory"
          type="number"
          min="1"
          required /></label
      ><label
        >模拟 GPU 槽位<input
          v-model.number="form.slots"
          type="number"
          min="0"
          required
      /></label>
    </div>
    <p class="hint">
      当前可用 {{ available }} 槽。申请量超过可用额度时，任务将进入队列。
    </p>
    <div class="actions">
      <router-link class="secondary" to="/demo/tasks">取消</router-link
      ><button class="primary">提交任务</button>
    </div>
  </form>
</template>
