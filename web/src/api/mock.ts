import { computed, reactive, ref, watch } from "vue";

export const states = [
  "运行中",
  "排队中",
  "等待集群",
  "已完成",
  "失败",
  "已取消",
] as const;
export type Status = (typeof states)[number];
export type Attempt = { state: Status; at: number; ended?: number };
export type Task = {
  id: string;
  name: string;
  tenant: string;
  slots: number;
  cpu: number;
  memory: number;
  priority: string;
  n: number;
  at: number;
  attempts: Attempt[];
};
type Tenant = { name: string; slug: string; held: number; target: number };
type Data = { capacity: number; tenants: Tenant[]; tasks: Task[] };
export const status = (t: Task) => t.attempts[t.attempts.length - 1].state;
export const active = (t: Task) => ["运行中", "等待集群"].includes(status(t));
const names = [
  "向量点积 · 基准测试",
  "批量数值计算 · 大样本",
  "精度回归验证",
  "矩阵输入预处理",
  "向量点积 · 小样本",
  "数值结果校验",
];
function seed(): Data {
  const tasks: Task[] = [];
  const now = Date.now();
  for (const [ti, tenant] of ["alpha", "beta"].entries()) {
    for (const [day, count] of [10, 14, 12, 17, 15, 20, 18].entries()) {
      for (let j = 0; j < count - ti * 5; j++) {
        const at = new Date(now);
        at.setDate(at.getDate() - 6 + day);
        at.setHours(0, 0, 0, 0);
        const span = day === 6 ? now - at.getTime() : 86400000;
        const time = at.getTime() + Math.floor((span * (j + 1)) / (count + 1));
        const recent = count - ti * 5 - j - 1;
        const state: Status =
          day === 6 && recent < 6
            ? (
                [
                  "运行中",
                  "已完成",
                  "排队中",
                  "等待集群",
                  "失败",
                  "运行中",
                ] as const
              )[recent]
            : "已完成";
        tasks.push({
          id: "TSK-" + (1000 + tasks.length),
          tenant,
          name: names[(recent + day) % 6],
          slots: state === "排队中" ? 4 : 1,
          cpu: 500,
          memory: 512,
          priority: recent % 3 === 0 ? "高" : "普通",
          n: 1000000,
          at: time,
          attempts: [
            {
              state,
              at: time,
              ended: ["已完成", "失败"].includes(state)
                ? time + 500
                : undefined,
            },
          ],
        });
      }
    }
  }
  return {
    capacity: 16,
    tenants: [
      { name: "算法研发组", slug: "alpha", held: 6, target: 6 },
      { name: "平台工程组", slug: "beta", held: 4, target: 4 },
    ],
    tasks,
  };
}
const key = "gridline.mock.v1";
function read(): Data {
  try {
    const saved = localStorage.getItem(key);
    if (saved) return JSON.parse(saved);
  } catch {}
  return seed();
}
export const db = reactive(read());
watch(db, () => localStorage.setItem(key, JSON.stringify(db)), {
  deep: true,
  flush: "post",
});
const savedTenant = localStorage.getItem("gridline.tenant");
export const tenantId = ref(
  db.tenants.find((t) => t.slug === savedTenant)?.slug ?? "alpha",
);
watch(tenantId, (id) => localStorage.setItem("gridline.tenant", id));
export const tenant = computed(() =>
  db.tenants.find((t) => t.slug === tenantId.value)!,
);
export const tasks = computed(() =>
  db.tasks
    .filter((t) => t.tenant === tenantId.value)
    .sort((a, b) => b.at - a.at),
);
export function used(id: string) {
  return db.tasks
    .filter((t) => t.tenant === id && active(t))
    .reduce((a, t) => a + t.slots, 0);
}
export const available = computed(() =>
  Math.max(0, tenant.value.target - used(tenantId.value)),
);
export function scan(id: string) {
  const t = db.tenants.find((x) => x.slug === id)!;
  t.held = Math.max(t.target, used(id));
  const order = ["高", "普通", "低"];
  const queue = db.tasks
    .filter((x) => x.tenant === id && status(x) === "排队中")
    .sort(
      (a, b) =>
        order.indexOf(a.priority) - order.indexOf(b.priority) ||
        a.attempts.at(-1)!.at - b.attempts.at(-1)!.at,
    );
  for (const x of queue)
    if (x.slots <= t.target - used(id)) x.attempts.at(-1)!.state = "运行中";
}
export function submit(
  input: Pick<Task, "name" | "slots" | "cpu" | "memory" | "n" | "priority">,
) {
  const at = Date.now(),
    id = "TSK-" + (1000 + db.tasks.length);
  db.tasks.push({
    ...input,
    at,
    id,
    tenant: tenantId.value,
    attempts: [{ state: "排队中", at }],
  });
  scan(tenantId.value);
  return id;
}
export function act(t: Task, action: "retry" | "cancel" | "finish") {
  const s = status(t);
  if (action === "retry" && s === "失败")
    t.attempts.push({ state: "排队中", at: Date.now() });
  else if (
    (action === "cancel" && s === "排队中") ||
    (action === "finish" && active(t))
  ) {
    Object.assign(t.attempts.at(-1)!, {
      state: action === "cancel" ? "已取消" : "已完成",
      ended: Date.now(),
    });
  }
  scan(t.tenant);
}
export function daySeries(days: number) {
  return Array.from({ length: days }, (_, i) => {
    const d = new Date();
    d.setDate(d.getDate() - days + 1 + i);
    const rows = tasks.value.filter(
      (t) => new Date(t.at).toDateString() === d.toDateString(),
    );
    return {
      label: d.getMonth() + 1 + "/" + d.getDate(),
      all: rows.length,
      done: rows.filter((t) => status(t) === "已完成").length,
    };
  });
}
export const fmt = (at: number) =>
  new Date(at).toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
