<script setup lang="ts">
import { computed, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import {
  Layers3,
  LayoutDashboard,
  ListTodo,
  Server,
  Plus,
  Menu,
} from "lucide-vue-next";
import Overview from "./Overview.vue";
import Nodes from "./Nodes.vue";
const route = useRoute(),
  router = useRouter(),
  mobile = ref(false);
const combined = computed(() => route.path === "/ledger");
const links = [
  { path: "/", title: "工作台", icon: LayoutDashboard },
  { path: "/tasks", title: "任务列表", icon: ListTodo },
  { path: "/tasks/new", title: "提交任务", icon: Plus },
  { path: "/resources", title: "集群资源", icon: Server },
];
const title = computed(
  () =>
    links.find((l) => l.path === route.path)?.title ??
    (combined.value ? "在线额度账本" : "任务详情"),
);
import LiveQueue from "../tasks/LiveQueue.vue";
const selectedTenant = ref("");
type Tenant = {
  tenant_id: string;
  name: string;
  held_slots: number;
  target_slots: number;
  used_slots: number;
};
type Snapshot = {
  total_slots: number;
  unallocated_slots: number;
  version: number;
  tenants: Tenant[];
};
type Identity = {
  executor?: "local" | "kubernetes";
  display_name: string;
  is_platform_admin: boolean;
  tenant_ids: string[];
};
const token = ref(""),
  user = ref<Identity>(),
  ledger = ref<Snapshot>(),
  tenants = ref<Tenant[]>([]);
const readAt = ref(0);
const editing = ref(""),
  target = ref(0),
  version = ref(0),
  busy = ref(false),
  message = ref("");
const allAllocations = ref(false);
const selectedName = computed(
  () =>
    tenants.value.find((t) => t.tenant_id === selectedTenant.value)?.name ??
    selectedTenant.value,
);
const visibleTenants = computed(() =>
  ledger.value && allAllocations.value
    ? tenants.value
    : tenants.value.filter((t) => t.tenant_id === selectedTenant.value),
);

function changeTenant(event: Event) {
  selectedTenant.value = (event.target as HTMLSelectElement).value;
  allAllocations.value = false;
  if (route.params.id) void router.replace("/tasks");
  void load();
}

async function request<T>(path: string, body?: object): Promise<T> {
  const res = await fetch(path, {
    method: body ? "PUT" : "GET",
    headers: {
      Authorization: "Bearer " + token.value,
      ...(body ? { "Content-Type": "application/json" } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json();
  if (!res.ok) {
    if (res.status === 409 && data.details) {
      ledger.value = data.details;
      tenants.value = data.details.tenants;
      editing.value = "";
    }
    throw new Error(data.code + " · " + data.message);
  }
  return data;
}
async function load() {
  busy.value = true;
  message.value = "";
  editing.value = "";
  try {
    const id = await request<Identity>("/api/me");
    if (id.is_platform_admin) {
      const v = await request<Snapshot>("/api/cluster/resources");
      ledger.value = v;
      tenants.value = v.tenants;
    } else {
      tenants.value = await Promise.all(
        id.tenant_ids.map((t) =>
          request<Tenant>(
            "/api/tenants/" + encodeURIComponent(t) + "/resources",
          ),
        ),
      );
    }
    readAt.value = Date.now();
    user.value = id;
    if (!id.tenant_ids.includes(selectedTenant.value))
      selectedTenant.value = id.tenant_ids[0] ?? "";
  } catch (e) {
    user.value = undefined;
    ledger.value = undefined;
    tenants.value = [];
    message.value = String(e);
  } finally {
    busy.value = false;
  }
}
function edit(id: string, n: number) {
  editing.value = id;
  target.value = n;
  version.value = ledger.value!.version;
  message.value = "";
}
async function save() {
  busy.value = true;
  message.value = "";
  try {
    const path =
      editing.value === "cluster"
        ? "/api/cluster/simulated-gpu-capacity"
        : "/api/tenants/" + encodeURIComponent(editing.value) + "/allocation";
    const v = await request<Snapshot>(path, {
      target_slots: target.value,
      expected_version: version.value,
    });
    ledger.value = v;
    tenants.value = v.tenants;
    editing.value = "";
    readAt.value = Date.now();
    message.value = "额度已保存";
  } catch (e) {
    message.value = String(e);
  } finally {
    busy.value = false;
  }
}
function logout() {
  selectedTenant.value = "";
  allAllocations.value = false;
  token.value = "";
  user.value = undefined;
  ledger.value = undefined;
  tenants.value = [];
  editing.value = "";
  message.value = "";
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
      <router-link to="/" class="brand"
        ><span class="logo"><Layers3 /></span>Gridline</router-link
      >
      <div class="side-label">平台导航</div>
      <nav>
        <router-link
          v-for="l in links"
          :key="l.path"
          :class="{ selected: route.path === l.path }"
          :to="l.path"
          @click="mobile = false"
          ><component :is="l.icon" :size="18" />{{ l.title }}</router-link
        >
      </nav>
      <div class="side-bottom">在线控制台</div>
    </aside>
    <div class="workspace">
      <header>
        <button
          class="mobile-toggle icon"
          aria-label="打开导航"
          @click="mobile = true"
        >
          <Menu /></button
        >控制台 / {{ title
        }}<span class="header-right">{{ user?.display_name }}</span>
      </header>
      <main>
        <router-link class="back" to="/demo">查看模拟演示</router-link>
        <div class="page-head">
          <div>
            <h1>{{ title }}</h1>
            <p>Go 服务 · SQLite 持久化</p>
          </div>
          <button v-if="user" :disabled="busy" @click="logout">
            退出 {{ user.display_name }}
          </button>
        </div>
        <form v-if="!user" class="card form-panel" @submit.prevent="load">
          <label
            >访问令牌<input
              v-model.trim="token"
              type="password"
              required
              autocomplete="off" /></label
          ><button class="primary" :disabled="busy">连接后端</button>
        </form>
        <template v-else>
          <section v-if="user.tenant_ids.length" class="card detail">
            <label
              >任务租户
              <select
                :value="selectedTenant"
                :disabled="busy"
                @change="changeTenant"
              >
                <option v-for="id in user.tenant_ids" :value="id">
                  {{ tenants.find((t) => t.tenant_id === id)?.name ?? id }}
                </option>
              </select></label
            >
          </section>
          <Overview
            v-if="route.path === '/' && selectedTenant"
            :key="selectedTenant"
            :token="token"
            :tenant="selectedTenant"
            :name="selectedName"
          />
          <section
            v-if="combined || route.path === '/resources'"
            class="card detail"
          >
            <div class="section-head">
              <h2>
                {{
                  allAllocations ? "全部租户额度" : selectedName + " · 租户额度"
                }}
              </h2>
              <button :disabled="busy" @click="load">刷新</button>
            </div>
            <p v-if="ledger">
              模拟 GPU 总量 {{ ledger.total_slots }} 槽 · 已预留
              {{ ledger.tenants.reduce((n, t) => n + t.used_slots, 0) }} 槽 ·
              未分配 {{ ledger.unallocated_slots }} 槽 · 版本
              {{ ledger.version }}
              <button
                :disabled="busy"
                @click="edit('cluster', ledger.total_slots)"
              >
                调整容量
              </button>
            </p>
            <button
              v-if="ledger"
              class="link-button"
              :disabled="busy"
              :aria-expanded="allAllocations"
              @click="
                allAllocations = !allAllocations;
                editing = '';
                message = '';
              "
            >
              {{ allAllocations ? "仅看当前租户" : "查看全部租户额度" }}
            </button>
            <p class="hint">
              平台额度账本 · {{ new Date(readAt).toLocaleString() }}
            </p>
            <div class="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>租户</th>
                    <th>持有额度</th>
                    <th>目标额度</th>
                    <th>使用中</th>
                    <th>可用</th>
                    <th>额度状态</th>
                    <th v-if="ledger">管理</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="t in visibleTenants" :key="t.tenant_id">
                    <td>{{ t.name }}</td>
                    <td>{{ t.held_slots }}</td>
                    <td>{{ t.target_slots }}</td>
                    <td>{{ t.used_slots }}</td>
                    <td>{{ Math.max(0, t.target_slots - t.used_slots) }}</td>
                    <td>
                      {{
                        t.held_slots > t.target_slots
                          ? "缩容中 · 待释放 " +
                            (t.held_slots - t.target_slots) +
                            " 槽"
                          : "已分配"
                      }}
                    </td>
                    <td v-if="ledger">
                      <button
                        :disabled="busy"
                        @click="edit(t.tenant_id, t.target_slots)"
                      >
                        调整
                      </button>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>
          <form
            v-if="editing && (combined || route.path === '/resources')"
            class="card form-panel"
            @submit.prevent="save"
          >
            <label
              >{{ editing }} · 目标槽位数<input
                type="number"
                min="0"
                required
                v-model.number="target" /></label
            ><button class="primary" :disabled="busy">保存</button>
            <button type="button" :disabled="busy" @click="editing = ''">
              取消
            </button>
          </form>
          <Nodes
            v-if="route.path === '/resources' && user.is_platform_admin"
            :token="token"
          />
          <LiveQueue
            v-if="
              selectedTenant && (combined || route.path.startsWith('/tasks'))
            "
            :key="selectedTenant + route.path"
            :tenant="selectedTenant"
            :tenant-name="selectedName"
            :executor="user.executor ?? 'local'"
            :token="token"
          />
        </template>
        <p v-if="message" role="status" class="hint">{{ message }}</p>
      </main>
    </div>
  </div>
</template>
