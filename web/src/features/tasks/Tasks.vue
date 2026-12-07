<script setup lang="ts">
import { ref, computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { Search, Plus } from "lucide-vue-next";
import { tasks, states, status } from "../../api/mock";
import TaskTable from "../../components/TaskTable.vue";
const route = useRoute(),
  router = useRouter();
const search = ref(String(route.query.q || "")),
  state = ref(String(route.query.state || "")),
  page = ref(1);
watch([search, state], () => {
  page.value = 1;
  router.replace({
    query: { q: search.value || undefined, state: state.value || undefined },
  });
});
const filtered = computed(() =>
  tasks.value.filter(
    (t) =>
      (!state.value || status(t) === state.value) &&
      (t.name + " " + t.id).toLowerCase().includes(search.value.toLowerCase()),
  ),
);
</script>
<template>
  <div class="page-head">
    <div>
      <h1>任务列表</h1>
      <p>查看执行状态、排队原因与历史记录。</p>
    </div>
    <router-link class="primary" to="/demo/tasks/new"
      ><Plus :size="16" />提交任务</router-link
    >
  </div>
  <section class="card">
    <div class="filters">
      <label
        ><Search :size="16" /><input
          v-model="search"
          aria-label="搜索任务"
          placeholder="搜索任务名称或 ID" /></label
      ><select v-model="state" aria-label="状态筛选">
        <option value="">全部状态</option>
        <option v-for="s in states">{{ s }}</option>
      </select>
    </div>
    <TaskTable :rows="filtered.slice((page - 1) * 10, page * 10)" full />
    <div class="pager">
      <span>共 {{ filtered.length }} 项</span
      ><button :disabled="page === 1" @click="page--">上一页</button>{{ page
      }}<button :disabled="page * 10 >= filtered.length" @click="page++">
        下一页
      </button>
    </div>
  </section>
</template>
