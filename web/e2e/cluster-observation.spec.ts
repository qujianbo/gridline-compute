import { expect, test } from "@playwright/test";

test("集群执行详情展示等待原因、节点和归属当前执行的日志", async ({ page }) => {
  const tenant = {
    tenant_id: "alpha",
    name: "算法研发组",
    held_slots: 1,
    target_slots: 1,
    used_slots: 1,
  };
  const record = {
    task_id: "demo",
    name: "集群点积",
    attempt_no: 1,
    executor: "kubernetes",
    state: "Pending",
    gpu_count: 1,
    priority: 1,
    reason: "Unschedulable: Insufficient cpu",
    result: null,
    job_name: "dot-demo-1",
    pod_name: "dot-demo-1-xyz",
    observed_at: 12345,
  };
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    async (route) => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/api/me")
        return route.fulfill({
          json: {
            display_name: "成员",
            is_platform_admin: false,
            tenant_ids: ["alpha"],
            executor: "kubernetes",
          },
        });
      if (path.endsWith("/resources")) return route.fulfill({ json: tenant });
      if (path.endsWith("/attempts/1/logs"))
        return route.fulfill({
          json: { text: "test log from dot", reason: "", observed_at: 12345 },
        });
      return route.fulfill({ json: [record] });
    },
  );
  await page.goto("/#/ledger");
  await page.getByLabel("访问令牌").fill("demo");
  await page.getByRole("button", { name: "连接后端" }).click();
  await page.getByRole("button", { name: "集群点积" }).click();
  await expect(
    page.getByText("Job dot-demo-1 · Pod dot-demo-1-xyz · 节点 待调度"),
  ).toBeVisible();
  await expect(
    page.getByRole("row").filter({ hasText: "集群点积" }),
  ).toContainText("Insufficient cpu");
  await page.getByRole("button", { name: "查看第 1 次日志" }).click();
  await expect(page.locator("pre")).toHaveText("test log from dot");
});
