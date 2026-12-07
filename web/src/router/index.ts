import { createRouter, createWebHashHistory } from "vue-router";
import Dashboard from "../features/Dashboard.vue";
import Tasks from "../features/tasks/Tasks.vue";
import Submit from "../features/tasks/Submit.vue";
import Detail from "../features/tasks/Detail.vue";
import Resources from "../features/resources/Resources.vue";
export default createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/demo", component: Dashboard, meta: { title: "工作台" } },
    { path: "/demo/tasks", component: Tasks, meta: { title: "任务列表" } },
    { path: "/demo/tasks/new", component: Submit, meta: { title: "提交任务" } },
    { path: "/demo/tasks/:id", component: Detail, meta: { title: "任务详情" } },
    {
      path: "/demo/resources",
      component: Resources,
      meta: { title: "集群资源" },
    },
    ...["/", "/tasks", "/tasks/new", "/tasks/:id", "/resources"].map(
      (path) => ({
        path,
        component: () => import("../features/resources/LiveLedger.vue"),
      }),
    ),
    {
      path: "/ledger",
      component: () => import("../features/resources/LiveLedger.vue"),
      meta: { title: "在线额度账本" },
    },
    { path: "/:pathMatch(.*)*", redirect: "/" },
  ],
});
