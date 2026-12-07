<script setup lang="ts">
import { computed, ref } from "vue";
import {
  Plus,
  Layers3,
  Activity,
  Hourglass,
  CheckCheck,
  ArrowUpRight,
  Cpu,
  CalendarDays,
  ArrowRight,
} from "lucide-vue-next";
import { tasks, tenant, tenantId, used, daySeries, status } from "../api/mock";
import TaskTable from "../components/TaskTable.vue";
const days = ref(7),
  series = computed(() => daySeries(days.value)),
  max = computed(() =>
    Math.max(4, Math.ceil(Math.max(...series.value.map((x) => x.all)) / 4) * 4),
  );
const metrics = computed(() => [
  {
    label: "任务总数",
    value: tasks.value.length,
    icon: Layers3,
    tone: "blue",
    note: "当前租户累计提交",
  },
  {
    label: "运行中",
    value: tasks.value.filter((x) => status(x) === "运行中").length,
    icon: Activity,
    tone: "teal",
    note: "正在执行的计算任务",
  },
  {
    label: "排队中",
    value: tasks.value.filter((x) => status(x) === "排队中").length,
    icon: Hourglass,
    tone: "amber",
    note: "等待模拟槽位分配",
  },
  {
    label: "已完成",
    value: tasks.value.filter((x) => status(x) === "已完成").length,
    icon: CheckCheck,
    tone: "violet",
    note: "成功结束的计算任务",
  },
]);
const occupied = computed(() => used(tenantId.value)),
  pct = computed(() =>
    tenant.value.held
      ? Math.round((100 * occupied.value) / tenant.value.held)
      : 0,
  );
</script>
<template>
  <div class="page-head">
    <div>
      <h1>工作台</h1>
      <p>查看{{ tenant.name }}的任务运行情况与资源使用情况。</p>
    </div>
    <router-link class="primary" to="/demo/tasks/new"
      ><Plus :size="17" />提交任务</router-link
    >
  </div>
  <section class="metrics">
    <article v-for="m in metrics" class="card metric">
      <div class="metric-top">
        {{ m.label
        }}<span :class="['chip', m.tone]"
          ><component :is="m.icon" :size="17"
        /></span>
      </div>
      <strong>{{ m.value }}</strong
      ><small>{{ m.note }}</small>
    </article>
  </section>
  <div class="chart-grid">
    <section class="card chart-card">
      <div class="section-head">
        <div>
          <h2>任务趋势</h2>
          <p>每日提交任务数量</p>
        </div>
        <label class="period"
          ><CalendarDays :size="14" /><select
            v-model.number="days"
            aria-label="趋势时间范围"
          >
            <option :value="7">近 7 天</option>
            <option :value="14">近 14 天</option>
          </select></label
        >
      </div>
      <div
        class="bar-chart"
        role="img"
        :aria-label="
          '近 ' + days + ' 天每日提交量：' + series.map((x) => x.all).join('、')
        "
      >
        <div class="axis">
          <span v-for="n in 5">{{ (max * (5 - n)) / 4 }}</span>
        </div>
        <div class="plot">
          <div class="gridlines"><i v-for="n in 5" /></div>
          <div class="bars">
            <div
              v-for="(v, i) in series"
              class="bar-col"
              :title="v.label + '：' + v.all + ' 个任务'"
            >
              <div
                class="bar"
                :class="{ last: i === series.length - 1 }"
                :style="{ height: (v.all / max) * 100 + '%' }"
              />
              <small v-if="days === 7 || i % 2 === 0">{{ v.label }}</small>
            </div>
          </div>
        </div>
      </div>
    </section>
    <section class="card chart-card">
      <div class="section-head">
        <div>
          <h2>槽位使用率</h2>
          <p>租户预分配的模拟 GPU</p>
        </div>
        <router-link to="/demo/resources" class="icon" aria-label="查看资源详情"
          ><ArrowUpRight :size="17"
        /></router-link>
      </div>
      <div class="donut-flex">
        <div class="donut" :style="{ '--pct': pct + '%' }">
          <div>
            <Cpu :size="17" /><strong>{{ pct }}<small>%</small></strong>
          </div>
        </div>
        <div class="legend">
          <p>
            <i class="blue-dot" />已占用 <b>{{ occupied }} 槽</b>
          </p>
          <p>
            <i class="pale-dot" />未占用 <b>{{ tenant.held - occupied }} 槽</b>
          </p>
          <div>
            持有额度 <b>{{ tenant.held }} 槽</b>
          </div>
        </div>
      </div>
    </section>
  </div>
  <section class="card">
    <div class="section-head">
      <h2>最近任务</h2>
      <router-link class="text-link" to="/demo/tasks"
        >查看全部 <ArrowRight :size="15"
      /></router-link>
    </div>
    <TaskTable :rows="tasks.slice(0, 5)" />
  </section>
</template>
