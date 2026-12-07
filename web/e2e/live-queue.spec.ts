import { test, expect } from "@playwright/test";
import { spawn, execFileSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { randomBytes } from "node:crypto";
import { createServer } from "node:net";

test("在线队列：排队、增配、失败重试和结果持久化", async ({ page }) => {
  test.setTimeout(90000);
  const dir = mkdtempSync(join(tmpdir(), "gridline-queue-")),
    db = join(dir, "ledger.db"),
    cmd = join(dir, "platform");
  const token = randomBytes(32).toString("hex");
  const socket = createServer();
  await new Promise<void>((resolve) => socket.listen(0, "127.0.0.1", resolve));
  const addr = socket.address();
  if (!addr || typeof addr === "string")
    throw new Error("test port unavailable");
  const address = "127.0.0.1:" + addr.port;
  await new Promise<void>((resolve, reject) =>
    socket.close((e) => (e ? reject(e) : resolve())),
  );
  let worker: ReturnType<typeof spawn> | undefined,
    closed: Promise<unknown> | undefined;
  try {
    execFileSync("go", ["build", "-o", cmd, "./cmd/platform"], {
      cwd: "../backend",
    });
    execFileSync(cmd, ["init", "-db", db], {
      env: {
        ...process.env,
        GRIDLINE_ADMIN_TOKEN: token,
        GRIDLINE_MEMBER_TOKEN: randomBytes(32).toString("hex"),
      },
    });
    worker = spawn(cmd, ["serve", "-db", db, "-listen", address]);
    closed = new Promise((resolve) => worker!.once("exit", resolve));
    await expect
      .poll(async () =>
        fetch("http://" + address + "/healthz")
          .then((r) => r.ok)
          .catch(() => false),
      )
      .toBe(true);
    await page.route(
      (url) => url.pathname.startsWith("/api/"),
      async (route) => {
        const url = new URL(route.request().url());
        url.host = address;
        const res = await route.fetch({ url: url.href });
        await route.fulfill({ response: res });
      },
    );
    await page.goto("/#/ledger");
    await page.getByLabel("访问令牌").fill(token);
    await page.getByRole("button", { name: "连接后端" }).click();
    await page.getByLabel("任务名称").fill("browser-dot");
    await page.getByLabel("运行等待").fill("0");
    await page
      .getByLabel("首次执行")
      .selectOption({ label: "模拟失败以验证重试" });
    await page.getByRole("button", { name: "提交在线任务" }).click();
    const row = page.locator("tr").filter({ hasText: "browser-dot" });
    await expect(row).toContainText("排队中");
    await page
      .getByRole("button", { name: "调整", exact: true })
      .first()
      .click();
    await page.getByLabel("目标槽位数").fill("1");
    await page.getByRole("button", { name: "保存" }).click();
    await expect(row).toContainText("失败");
    await row.getByRole("button", { name: "重试" }).click();
    await expect(row).toContainText("1000000");
    await expect(row).toContainText("已完成");
    await expect(
      page.getByText("第 1 次 · 失败", { exact: false }),
    ).toBeVisible();
    await expect(
      page.getByText("第 2 次 · 已完成", { exact: false }),
    ).toBeVisible();
    await Promise.all([
      page.waitForResponse(
        (r) => r.url().endsWith("/api/cluster/resources") && r.status() === 200,
      ),
      page.getByRole("button", { name: "刷新", exact: true }).click(),
    ]);
    await expect(
      page.locator("tr").filter({ hasText: "算法研发组" }).locator("td").nth(3),
    ).toHaveText("0");
    await page.getByRole("link", { name: "工作台", exact: true }).click();
    await expect(
      page.getByRole("heading", { name: "近七日提交量（UTC）" }),
    ).toBeVisible();
    await page.getByRole("link", { name: "提交任务", exact: true }).click();
    await page.getByLabel("任务名称").fill("default-cpu");
    await page.getByLabel("运行等待").fill("0");
    await page.getByRole("button", { name: "提交在线任务" }).click();
    await expect(
      page.getByRole("heading", { name: "执行历史 · default-cpu" }),
    ).toBeVisible();
    await expect(page.getByText(/第 1 次 · 已完成 · 1000000/)).toBeVisible();
    await page.getByLabel("任务租户").selectOption("beta");
    await expect(page).toHaveURL(/#\/tasks$/);
    await expect(page.getByText("当前租户尚无任务")).toBeVisible();
    await page.getByRole("link", { name: "集群资源", exact: true }).click();
    await expect(page.getByText(/本机 CPU 执行模式/)).toBeVisible();
  } finally {
    await page.unrouteAll({ behavior: "wait" });
    await page.close();
    if (worker) {
      worker.kill("SIGTERM");
      await closed;
    }
    rmSync(dir, { recursive: true, force: true });
  }
});
