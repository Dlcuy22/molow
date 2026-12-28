#!/usr/bin/env python3
"""Render an indented memory timeline from a process_monitor JSON profile."""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path


def format_mb(value: float | None) -> str:
    if value is None:
        return "-"
    return f"{value:.1f}"


def format_ts(timestamp: str) -> str:
    if "T" in timestamp:
        time_part = timestamp.split("T", 1)[1]
        for sep in ("+", "-", "Z"):
            if sep in time_part:
                time_part = time_part.split(sep, 1)[0]
                break
        return time_part
    return timestamp


def collect_processes(
    samples: list[dict],
) -> tuple[list[tuple[int, str, str]], list[dict[tuple[int, str, str], dict]]]:
    proc_keys: list[tuple[int, str, str]] = []
    seen: set[tuple[int, str, str]] = set()
    by_sample: list[dict[tuple[int, str, str], dict]] = []

    for sample in samples:
        proc_map: dict[tuple[int, str, str], dict] = {}
        for proc in sample.get("processes") or []:
            key = (
                int(proc.get("pid", 0)),
                str(proc.get("role") or proc.get("name") or "unknown"),
                str(proc.get("name") or ""),
            )
            proc_map[key] = proc
            if key not in seen:
                seen.add(key)
                proc_keys.append(key)
        by_sample.append(proc_map)

    return proc_keys, by_sample


def matches_target(key: tuple[int, str, str], targets: list[str]) -> bool:
    if not targets:
        return True
    pid, role, name = key
    pid_s = str(pid)
    role_l = role.lower()
    name_l = name.lower()
    for raw in targets:
        for tok in raw.split(","):
            t = tok.strip().lower()
            if not t:
                continue
            if t == pid_s or t in role_l or t in name_l:
                return True
    return False


def render_target_list(data: dict) -> str:
    samples = data.get("samples") or []
    if not samples:
        return "No samples found."
    proc_keys, _ = collect_processes(samples)
    lines = ["Targets:"]
    for pid, role, name in proc_keys:
        lines.append(f"  {role} (pid {pid}, {name})")
    return "\n".join(lines)


def format_elapsed(sample: dict) -> str:
    elapsed = sample.get("elapsed_s")
    if isinstance(elapsed, (int, float)):
        return f"{elapsed:.1f}s"
    return format_ts(str(sample.get("timestamp", "")))


def filter_samples(
    samples: list[dict], start_s: float | None = None, end_s: float | None = None
) -> list[dict]:
    if start_s is None and end_s is None:
        return samples
    out: list[dict] = []
    for sample in samples:
        elapsed = sample.get("elapsed_s")
        if not isinstance(elapsed, (int, float)):
            continue
        if start_s is not None and elapsed < start_s:
            continue
        if end_s is not None and elapsed > end_s:
            continue
        out.append(sample)
    return out


def render_timeline(
    data: dict,
    targets: list[str] | None = None,
    start_s: float | None = None,
    end_s: float | None = None,
) -> str:
    samples = filter_samples(data.get("samples") or [], start_s, end_s)
    if not samples:
        return "No samples found."

    first = samples[0]
    last = samples[-1]
    start_ts = format_elapsed(first)
    end_ts = format_elapsed(last)
    start_uss = (first.get("totals") or {}).get("uss_mb")
    end_uss = (last.get("totals") or {}).get("uss_mb")

    lines: list[str] = [
        f"[{start_ts}] {format_mb(start_uss)} -> [{end_ts}] {format_mb(end_uss)}"
    ]

    proc_keys, by_sample = collect_processes(samples)
    filtered = [k for k in proc_keys if matches_target(k, targets or [])]
    if not filtered:
        lines.append("No matching targets.")
        return "\n".join(lines)

    metrics = (
        ("USS", "uss_mb"),
        ("RSS", "rss_mb"),
        ("Private", "private_mb"),
    )

    for key in filtered:
        pid, role, _name = key
        uss_vals = [proc_map[key].get("uss_mb") for proc_map in by_sample if key in proc_map]
        uss_start = format_mb(uss_vals[0]) if uss_vals else "-"
        uss_end = format_mb(uss_vals[-1]) if uss_vals else "-"
        lines.append(f"{role} (pid {pid}): [{start_ts}] {uss_start} -> [{end_ts}] {uss_end}")
        for label, field in metrics:
            raw_vals = [proc_map[key].get(field) for proc_map in by_sample if key in proc_map]
            m_start = format_mb(raw_vals[0]) if raw_vals else "-"
            m_end = format_mb(raw_vals[-1]) if raw_vals else "-"
            series = [
                format_mb(proc_map[key].get(field)) if key in proc_map else "-"
                for proc_map in by_sample
            ]
            lines.append(f"  {label} ({m_start} -> {m_end}):")
            lines.append(f"    {' -> '.join(series)}")

    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Visualize per-process memory timeline from a process_monitor profile."
    )
    parser.add_argument("profile", type=Path, help="Path to profile JSON file")
    parser.add_argument(
        "-t",
        "--target",
        action="append",
        default=[],
        help="Filter by target role, process name, or PID (repeatable or comma-separated)",
    )
    parser.add_argument(
        "-tl",
        "--target-list",
        action="store_true",
        help="List available targets in the profile and exit",
    )
    parser.add_argument(
        "--from",
        dest="start_s",
        type=float,
        default=None,
        help="Start of elapsed-seconds window (inclusive)",
    )
    parser.add_argument(
        "--to",
        dest="end_s",
        type=float,
        default=None,
        help="End of elapsed-seconds window (inclusive)",
    )
    args = parser.parse_args(argv)

    try:
        data = json.loads(args.profile.read_text(encoding="utf-8"))
    except OSError as exc:
        print(f"error: failed to read {args.profile}: {exc}", file=sys.stderr)
        return 1
    except json.JSONDecodeError as exc:
        print(f"error: invalid JSON in {args.profile}: {exc}", file=sys.stderr)
        return 1

    if args.target_list:
        print(render_target_list(data))
        return 0

    print(render_timeline(data, args.target, args.start_s, args.end_s))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
