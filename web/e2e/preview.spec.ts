import { test, expect } from "@playwright/test";

test("排队、增配、完成以及租户隔离", async ({ page }) => {
  await page.goto("/#/demo");
  await page.getByRole("link", { name: "提交任务" }).click();
  await page.getByLabel("任务名称").fill("演示任务 QA");
  await page.getByLabel("模拟 GPU 槽位").fill("5");
  await page.getByRole("button", { name: "提交任务" }).click();
  await page.waitForURL(/tasks\/TSK-/);
  const detail = page.url();
  await expect(page.getByText("等待槽位：", { exact: false })).toBeVisible();
  await page.getByRole("link", { name: "集群资源", exact: true }).click();
  await page.getByRole("button", { name: "调整额度" }).first().click();
  await page.getByRole("spinbutton").fill("12");
  await page.getByRole("button", { name: "保存" }).click();
  await page.goto(detail);
  await page.getByRole("button", { name: "模拟完成执行" }).click();
  await expect(page.locator("pre")).toContainText("result=1000000");
  await page.getByLabel("切换租户").selectOption("beta");
  await page.goto(detail);
  await expect(page.getByText("当前租户中未找到该任务。")).toBeVisible();
});

test("移动端可导航且页面没有横向溢出", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/#/demo");
  await expect(page.getByRole("heading", { name: "工作台" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    390,
  );
  await page.getByRole("button", { name: "打开导航" }).click();
  await page.getByRole("link", { name: "任务列表" }).click();
  await expect(page.getByRole("heading", { name: "任务列表" })).toBeVisible();
});
