"""Run A1–A11 against a fresh Helm release on a dedicated CPU test cluster."""
import argparse
import json
import re
import subprocess
import sys
import time
import uuid
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--context", required=True)
parser.add_argument("--namespace", default="gridline-test")
parser.add_argument("--release", default="gridline")
parser.add_argument("--admin-token-file", type=Path, required=True)
args = parser.parse_args()
token = args.admin_token_file.read_text().strip()
kubectl = ["kubectl", "--context", args.context]
helm = ["helm", "--kube-context", args.context, "-n", args.namespace]
chart = str(Path(__file__).resolve().parents[1] / "chart")
tenant = "/api/tenants/alpha"
tasks = tenant + "/tasks"
cluster = "/api/cluster/resources"
forward = None
base = ""
case = 1


def command(*argv):
    return subprocess.check_output(argv, text=True, timeout=240)


def kjson(*argv):
    return json.loads(command(*kubectl, *argv, "-o", "json"))


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def connect():
    global forward, base
    if forward:
        forward.terminate()
        forward.wait(timeout=15)
    forward = subprocess.Popen(
        [*kubectl, "-n", args.namespace, "port-forward", "--address", "127.0.0.1",
         "svc/" + args.release, ":8080"], stdout=subprocess.PIPE, text=True)
    line = forward.stdout.readline()
    match = re.search(r"127\.0\.0\.1:(\d+)", line)
    require(match, "port-forward failed: " + line)
    base = "http://127.0.0.1:" + match[1]


def api(path, body=None, method=None, key=None, expected=200):
    headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
    if key:
        headers["Idempotency-Key"] = key
    req = Request(base + path, headers=headers, method=method,
                  data=json.dumps(body).encode() if body is not None else None)
    try:
        response = urlopen(req, timeout=15)
    except HTTPError as exc:
        response = exc
    with response:
        raw = response.read().decode()
        require(response.status == expected, f"{path}: HTTP {response.status} {raw}")
        return raw if path == "/metrics" else json.loads(raw) if raw else None


def wait(fn, why):
    deadline = time.monotonic() + 220
    while time.monotonic() < deadline:
        value = fn()
        if value:
            return value
        time.sleep(1)
    raise RuntimeError("timeout: " + why)


def finished(evidence):
    global case
    print(json.dumps({"case": f"A{case}", "status": "通过", "evidence": evidence},
                     ensure_ascii=False), flush=True)
    case += 1


def update(target, *, capacity=False, expected=200):
    path = "/api/cluster/simulated-gpu-capacity" if capacity else tenant + "/allocation"
    return api(path, {"target_slots": target, "expected_version": api(cluster)["version"]},
               "PUT", expected=expected)


def submit(name, slots=0, seconds=0, priority=1, fail=False, key=None):
    body = {"name": name, "gpu_count": slots, "cpu_m": 100, "memory_mib": 64,
            "priority": priority, "parameters": {"n": 1000000, "duration_seconds": seconds,
                                                "fail_first": fail}}
    return api(tasks, body, key=key or str(uuid.uuid4()))["task_id"]


def attempt(task):
    return api(tasks + "/" + task)[-1]


def state(task, target):
    def check():
        row = attempt(task)
        if row["state"] == target:
            return row
        require(row["state"] not in ("Succeeded", "Failed", "Cancelled"),
                f"{task}: expected {target}, got {row}")
    return wait(check, task + " " + target)


def success(task):
    row = state(task, "Succeeded")
    require(row["result"] == 1000000, str(row))
    return row


def objects(kind, task):
    return kjson("-n", "gridline-alpha", "get", kind, "-l", "task_id=" + task)["items"]


def job_uid(task):
    entries = objects("jobs", task)
    require(len(entries) == 1, f"{task} has {len(entries)} jobs")
    return entries[0]["metadata"]["uid"]


def used():
    return api(tenant + "/resources")["used_slots"]


def upgrade(selector):
    command(*helm, "upgrade", args.release, chart, "--reuse-values",
            "--set-string", "workloadNodeSelector=" + selector, "--wait", "--timeout", "3m")
    connect()


def restart():
    command(*kubectl, "-n", args.namespace, "rollout", "restart", "deployment/" + args.release)
    command(*kubectl, "-n", args.namespace, "rollout", "status", "deployment/" + args.release,
            "--timeout=3m")
    connect()


def run():
    ns = kjson("get", "namespace", args.namespace)
    require(ns["metadata"].get("labels", {}).get("gridline.io/acceptance") == "true",
            "expected an explicitly labeled acceptance namespace")
    connect()
    snap = api(cluster)
    require(snap["version"] == 1 and snap["total_slots"] == snap["unallocated_slots"] == 2,
            "a fresh two-slot ledger is required")
    require(all(not api("/api/tenants/" + t["tenant_id"] + "/tasks") for t in snap["tenants"]),
            "expected empty tenant histories")
    nodes = api("/api/cluster/nodes")
    actual = kjson("get", "nodes")["items"]
    ready = {n["metadata"]["name"]: any(c["type"] == "Ready" and c["status"] == "True"
             for c in n["status"]["conditions"]) for n in actual}
    require(nodes["source"] == "kubernetes" and any(ready.values()) and
            {n["name"]: n["ready"] for n in nodes["nodes"]} == ready, "node observation mismatch")
    finished({"nodes": nodes["nodes"], "slots": 2, "cluster": json.loads(command(*kubectl, "version", "-o", "json"))["serverVersion"]["gitVersion"],
              "release": json.loads(command(*helm, "get", "values", args.release, "--all", "-o", "json"))})

    baseline = submit("A2 CPU")
    row = success(baseline)
    pods = objects("pods", baseline)
    require(len(pods) == 1 and pods[0]["spec"]["nodeName"] == row["node_name"],
            "missing workload pod or node")
    finished({"task": baseline, "job": job_uid(baseline), "pod": row["pod_name"],
              "node": row["node_name"], "result": row["result"]})

    update(1)
    task = submit("A3 reserved", 1, 10)
    state(task, "Running")
    require(used() == 1, "reservation missing")
    resources = objects("jobs", task)[0]["spec"]["template"]["spec"]["containers"][0]["resources"]
    require(all("nvidia.com/gpu" not in v for v in resources.values()), "hardware GPU requested")
    row = success(task)
    require(used() == 0, "reservation retained")
    finished({"task": task, "resources": resources, "result": row["result"]})

    blocker = submit("A4 holder", 1, 18)
    state(blocker, "Running")
    low = submit("A4 low", 1, priority=0)
    high = submit("A4 high", 1, priority=2)
    state(low, "Queued")
    state(high, "Queued")
    end = success(blocker)
    h, l = success(high), success(low)
    require(end["finished_at"] <= h["reserved_at"] < l["reserved_at"] and used() == 0,
            "priority order or release incorrect")
    finished({"high_reserved": h["reserved_at"], "low_reserved": l["reserved_at"]})

    label = "gridline.io/acceptance=" + uuid.uuid4().hex
    upgrade(label)
    pending = submit("A5 placement")
    wait(lambda: "Unschedulable" in attempt(pending)["reason"], "scheduler reason")
    row = state(pending, "Pending")
    pod = objects("pods", pending)[0]
    conditions = pod["status"]["conditions"]
    require(any(c["type"] == "PodScheduled" and c["reason"] in row["reason"] and
                c["message"] in row["reason"] for c in conditions), "scheduler diagnosis differs")
    command(*kubectl, "-n", "gridline-alpha", "delete", "job", row["job_name"],
            "--cascade=foreground", "--wait=true")
    state(pending, "Failed")
    upgrade("")
    finished({"task": pending, "pod": pod["metadata"]["name"], "reason": row["reason"]})

    retry = submit("A6 retry", fail=True)
    first = state(retry, "Failed")
    api(tasks + "/" + retry + "/retry", {"attempt_no": 1}, expected=204)
    second = success(retry)
    require(first["exit_code"] not in (0, None) and second["attempt_no"] == 2 and
            len(objects("jobs", retry)) == 2, "retry history mismatch")
    cancel = submit("A6 cancel", 3)
    state(cancel, "Queued")
    api(tasks + "/" + cancel + "/cancel", {"attempt_no": 1}, expected=204)
    state(cancel, "Cancelled")
    require(not objects("jobs", cancel), "cancelled task has a Job")
    finished({"retry": retry, "exit": first["exit_code"], "result": second["result"], "cancel": cancel})

    key = str(uuid.uuid4())
    recovering = submit("A7 restart", 1, 35, key=key)
    state(recovering, "Running")
    uid = job_uid(recovering)
    restart()
    require(submit("A7 restart", 1, 35, key=key) == recovering, "idempotency mismatch")
    success(recovering)
    require(job_uid(recovering) == uid and used() == 0, "recovery changed reservation or Job")
    finished({"task": recovering, "job": uid})

    upgrade("")
    counts = api("/metrics")
    require(all(k in counts for k in ("gridline_tasks", "gridline_queue_seconds_sum",
                "gridline_reserved_slots", "gridline_execution_seconds_count")), "missing metrics")
    finished({"retained_task": success(baseline)["task_id"], "metrics": counts.splitlines()})

    update(0)
    update(0, capacity=True)
    waiting = submit("A9 waits", 1)
    cpu = submit("A9 CPU")
    success(cpu)
    row = state(waiting, "Queued")
    require(row["reason"] and not objects("jobs", waiting), "missing quota diagnosis")
    api(tasks + "/" + waiting + "/cancel", {"attempt_no": 1}, expected=204)
    finished({"cpu": cpu, "waiting": waiting, "reason": row["reason"]})

    update(2, capacity=True)
    update(2)
    active = [submit("A10 long", 1, 130), submit("A10 medium", 1, 65)]
    for task in active:
        state(task, "Running")
    uids = [job_uid(task) for task in active]
    extra = [submit("A10 extra", 1, 45) for _ in range(2)]
    update(4, capacity=True)
    for task in extra:
        state(task, "Queued")
    update(4)
    for task in extra:
        state(task, "Running")
    restart()
    require(api(cluster)["total_slots"] == 4 and used() == 4 and
            [job_uid(task) for task in active] == uids, "expansion or recovery mismatch")
    finished({"original_job_uids": uids, "admitted": extra, "used": 4})

    update(1)
    update(1, capacity=True, expected=409)
    delayed = submit("A11 waits", 1)
    cpu = submit("A11 CPU")
    success(cpu)
    wait(lambda: used() == 1, "outstanding reservations to drain to one")
    require(state(delayed, "Queued")["reserved_at"] is None, "new task admitted early")
    update(1, capacity=True)
    old = [success(task) for task in active + extra]
    last = success(delayed)
    require(last["reserved_at"] >= max(row["finished_at"] for row in old) and used() == 0,
            "unsafe shrink")
    finished({"cpu": cpu, "drained": [row["task_id"] for row in old], "next": delayed})


if __name__ == "__main__":
    try:
        run()
    except Exception as exc:
        print(json.dumps({"case": f"A{case}", "status": "未通过", "error": str(exc)},
                         ensure_ascii=False), flush=True)
        for remaining in range(case + 1, 12):
            print(json.dumps({"case": f"A{remaining}", "status": "未运行"}, ensure_ascii=False))
        sys.exit(1)
    finally:
        if forward:
            forward.terminate()
            forward.wait(timeout=15)
