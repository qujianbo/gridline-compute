<script setup lang="ts">
import { Box, ChevronRight } from "lucide-vue-next";
import { type Task, status, fmt, available } from "../api/mock";
import Badge from "./Badge.vue";
defineProps<{ rows: Task[]; full?: boolean }>();
</script>
<template>
  <div class="table-scroll">
    <table>
      <thead>
        <tr>
          <th>任务名称</th>
          <th>状态</th>
          <th>模拟 GPU</th>
          <th>优先级</th>
          <th v-if="full">等待原因</th>
          <th>提交时间</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="t in rows"
          :key="t.id"
          @click="$router.push('/demo/tasks/' + t.id)"
        >
          <td>
            <router-link class="task-name" :to="'/demo/tasks/' + t.id"
              ><span class="task-icon"><Box :size="16" /></span
              ><span
                >{{ t.name }}<small>{{ t.id }}</small></span
              ></router-link
            >
          </td>
          <td><Badge :value="status(t)" /></td>
          <td class="mono">{{ t.slots }} 槽</td>
          <td>
            <span :class="{ high: t.priority === '高' }">{{ t.priority }}</span>
          </td>
          <td v-if="full">
            {{
              status(t) === "排队中"
                ? "需要 " + t.slots + " 槽，可用 " + available
                : status(t) === "等待集群"
                  ? "等待 Pod 调度"
                  : "—"
            }}
          </td>
          <td class="mono muted">{{ fmt(t.at) }}</td>
          <td><ChevronRight :size="15" /></td>
        </tr>
      </tbody>
    </table>
    <p v-if="!rows.length" class="empty">没有符合条件的任务</p>
  </div>
</template>
