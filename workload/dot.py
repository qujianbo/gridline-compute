"""CPU 全一向量点积基线。逐项累加，内存占用与规模无关。"""
import argparse
import json
import time

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--size", type=int, default=1_000_000)
    parser.add_argument("--slots", type=int, default=0)
    parser.add_argument("--seconds", type=int, default=0)
    parser.add_argument("--attempt", type=int, default=1)
    parser.add_argument("--fail-first", action="store_true")
    args = parser.parse_args()
    if args.size < 1 or args.slots < 0 or args.seconds < 0 or args.attempt < 1:
        parser.error("invalid size, slots, duration or attempt")
    start = time.monotonic()
    time.sleep(args.seconds)
    if args.fail_first and args.attempt == 1:
        raise SystemExit("simulated first attempt failure")
    result = sum(1 * 1 for _ in range(args.size))
    print(json.dumps(dict(N=args.size, result=result, requested_slots=args.slots,
                          execution_backend="cpu", gpu_mode="simulated",
                          elapsed_seconds=time.monotonic()-start)))

if __name__ == "__main__":
    main()
