import { expect, test } from "@playwright/test";

test("切换任务租户立即更新额度、草稿、任务和历史", async ({ page }) => {
  const tenants = [
    {
      tenant_id: "alpha",
      name: "算法研发组",
      held_slots: 2,
      target_slots: 2,
      used_slots: 1,
    },
    {
      tenant_id: "beta",
      name: "平台工程组",
      held_slots: 3,
      target_slots: 3,
      used_slots: 0,
    },
  ];
  let delayAlpha = false,
    release!: () => void,
    observed!: () => void;
  const waiting = new Promise<void>((resolve) => {
    observed = resolve;
  });
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route(
    (url) => url.pathname.startsWith("/api/"),
    async (route) => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/api/me")
        return route.fulfill({
          json: {
            display_name: "管理员",
            is_platform_admin: true,
            tenant_ids: ["alpha", "beta"],
          },
        });
      if (path === "/api/cluster/resources")
        return route.fulfill({
          json: { version: 5, total_slots: 8, unallocated_slots: 3, tenants },
        });
      const beta = path.includes("/beta/");
      if (delayAlpha && !beta) {
        observed();
        await gate;
      }
      return route
        .fulfill({
          json: [
            {
              task_id: beta ? "b" : "a",
              name: beta ? "乙任务" : "甲任务",
              attempt_no: 1,
              state: "Running",
              gpu_count: 1,
              priority: 1,
              reason: "",
              result: null,
            },
          ],
        })
        .catch(() => {});
    },
  );
  try {
    await page.goto("/#/ledger");
    await page.getByLabel("访问令牌").fill("demo");
    await page.getByRole("button", { name: "连接后端" }).click();
    await page.getByRole("button", { name: "甲任务" }).click();
    await expect(
      page.getByRole("heading", { name: "执行历史 · 甲任务" }),
    ).toBeVisible();
    await page.getByLabel("任务名称").fill("甲草稿");
    await page
      .getByRole("button", { name: "调整", exact: true })
      .first()
      .click();
    delayAlpha = true;
    await waiting;
    await page.getByLabel("任务租户").selectOption("beta");
    release();
    await expect(page.getByRole("button", { name: "乙任务" })).toBeVisible();
    await expect(page.getByRole("button", { name: "甲任务" })).toHaveCount(0);
    await expect(
      page.getByRole("heading", { name: "执行历史 · 甲任务" }),
    ).toHaveCount(0);
    await expect(page.getByLabel("任务名称")).toHaveValue("");
    await expect(page.getByLabel("目标槽位数")).toHaveCount(0);
    await expect(
      page.getByRole("row").filter({ hasText: "算法研发组" }),
    ).toHaveCount(0);
    await expect(
      page.getByRole("row").filter({ hasText: "平台工程组" }),
    ).toContainText("3");
    await page.getByLabel("任务租户").selectOption("alpha");
    await expect(page.getByRole("button", { name: "甲任务" })).toBeVisible();
  } finally {
    release();
    await page.unrouteAll({ behavior: "wait" });
  }
});
