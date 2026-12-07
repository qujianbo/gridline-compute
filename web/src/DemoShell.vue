<script setup lang="ts">
import { ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import {
  Layers3,
  LayoutDashboard,
  ListTodo,
  Server,
  ChevronRight,
  ChevronsUpDown,
  PanelLeft,
  Box,
  Network,
} from "lucide-vue-next";
import { tenantId, db } from "./api/mock";
const route = useRoute(),
  router = useRouter(),
  mobile = ref(false);
const nav = [
  { url: "/demo", label: "工作台", icon: LayoutDashboard },
  { url: "/demo/tasks", label: "任务列表", icon: ListTodo },
  { url: "/demo/resources", label: "集群资源", icon: Server },
];
function change(e: Event) {
  tenantId.value = (e.target as HTMLSelectElement).value;
  router.push("/demo");
  mobile.value = false;
}
</script>
<template>
  <div class="shell">
    <button
      v-if="mobile"
      class="scrim"
      aria-label="关闭导航"
      @click="mobile = false"
    ></button>
    <aside :class="{ open: mobile }">
      <router-link class="brand" to="/demo"
        ><span class="logo"><Layers3 :size="24" /></span>Gridline</router-link
      >
      <div class="side-label">工作空间</div>
      <div class="tenant-select">
        <Box :size="16" /><select
          :value="tenantId"
          aria-label="切换租户"
          @change="change"
        >
          <option v-for="t in db.tenants" :value="t.slug">
            {{ t.name }}
          </option></select
        ><ChevronsUpDown :size="14" />
      </div>
      <div class="side-label nav-label">平台导航</div>
      <nav>
        <router-link
          v-for="n in nav"
          :to="n.url"
          :class="{
            selected:
              n.url === '/demo'
                ? route.path === '/demo'
                : route.path.startsWith(n.url),
          }"
          @click="mobile = false"
          ><component :is="n.icon" :size="18" />{{ n.label }}</router-link
        >
      </nav>
      <div class="side-bottom">
        <Network :size="16" /><span>本地演示环境</span><i class="green-dot" />
      </div>
    </aside>
    <div class="workspace">
      <header>
        <button
          class="mobile-toggle icon"
          aria-label="打开导航"
          @click="mobile = true"
        >
          <PanelLeft /></button
        ><span>控制台</span><ChevronRight :size="14" /><b>{{
          route.meta.title
        }}</b>
        <div class="header-right">
          <span class="demo"><i class="blue-dot" />模拟数据</span
          ><span class="avatar">管</span><strong>平台管理员</strong>
        </div>
      </header>
      <main><router-view :key="tenantId + route.path" /></main>
    </div>
  </div>
</template>
