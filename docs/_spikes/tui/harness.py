#!/usr/bin/env python3
"""PTY driver for the TUI framework spike.

Runs a prototype on a real pty, captures every raw output byte, feeds keys
programmatically with send timestamps, triggers a real SIGWINCH resize, and
samples CPU/RSS from /proc while it animates.

Usage:
  harness.py --name bt --out RESULTS_DIR -- ./app-bt -dur 10s -fps 60 ...
"""
import argparse
import fcntl
import json
import os
import pty
import select
import signal
import struct
import sys
import termios
import time

COLS, ROWS = 120, 40
RESIZE_COLS, RESIZE_ROWS = 92, 30


def set_winsize(fd, rows, cols):
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


def read_proc(pid):
    try:
        with open(f"/proc/{pid}/stat") as f:
            parts = f.read().rsplit(") ", 1)[1].split()
        utime, stime = int(parts[11]), int(parts[12])
        with open(f"/proc/{pid}/status") as f:
            rss = 0
            threads = 0
            for line in f:
                if line.startswith("VmRSS:"):
                    rss = int(line.split()[1])
                elif line.startswith("Threads:"):
                    threads = int(line.split()[1])
        return (utime + stime), rss, threads
    except Exception:
        return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--name", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--keys-at", type=float, default=3.0,
                    help="seconds into the run to start sending keys")
    ap.add_argument("--nkeys", type=int, default=10)
    ap.add_argument("--resize-at", type=float, default=6.0)
    ap.add_argument("--keyseq", default="jjjkj gj")
    ap.add_argument("--timeout", type=float, default=40.0)
    ap.add_argument("cmd", nargs=argparse.REMAINDER)
    a = ap.parse_args()
    cmd = a.cmd[1:] if a.cmd and a.cmd[0] == "--" else a.cmd

    os.makedirs(a.out, exist_ok=True)
    raw_path = os.path.join(a.out, f"{a.name}.raw")
    meta_path = os.path.join(a.out, f"{a.name}.harness.json")

    master, slave = pty.openpty()
    set_winsize(slave, ROWS, COLS)

    pid = os.fork()
    if pid == 0:
        os.setsid()
        fcntl.ioctl(slave, termios.TIOCSCTTY, 0)
        os.dup2(slave, 0)
        os.dup2(slave, 1)
        os.dup2(slave, 2)
        if slave > 2:
            os.close(slave)
        os.close(master)
        env = dict(os.environ)
        env["TERM"] = "xterm-256color"
        env["COLORTERM"] = "truecolor"
        env["LINES"] = str(ROWS)
        env["COLUMNS"] = str(COLS)
        for k in ("TMUX", "TMUX_PANE"):
            env.pop(k, None)
        os.execvpe(cmd[0], cmd, env)
        os._exit(127)

    os.close(slave)
    out = open(raw_path, "wb")
    t0 = time.time()
    key_sends = []
    samples = []
    resized = False
    keys_sent = 0
    keyseq = a.keyseq
    next_key_t = a.keys_at
    last_sample = 0.0
    total_bytes = 0
    # bytes seen per 0.5s bucket, to detect paint cadence
    buckets = {}
    exit_status = None

    while True:
        now = time.time() - t0
        if now > a.timeout:
            os.kill(pid, signal.SIGKILL)
            break
        # keys
        if keys_sent < a.nkeys and now >= next_key_t:
            ch = keyseq[keys_sent % len(keyseq)]
            key_sends.append({"i": keys_sent, "ch": ch, "t_unix_ns": time.time_ns()})
            os.write(master, ch.encode())
            keys_sent += 1
            next_key_t += 0.12
        # resize
        if not resized and now >= a.resize_at:
            set_winsize(master, RESIZE_ROWS, RESIZE_COLS)
            os.kill(pid, signal.SIGWINCH)
            resized = True
            resize_offset = total_bytes
        # sample
        if now - last_sample >= 0.25:
            s = read_proc(pid)
            if s:
                samples.append({"t": round(now, 3), "cpu_ticks": s[0],
                                "rss_kb": s[1], "threads": s[2]})
            last_sample = now
        r, _, _ = select.select([master], [], [], 0.05)
        if r:
            try:
                data = os.read(master, 1 << 16)
            except OSError:
                data = b""
            if not data:
                break
            out.write(data)
            total_bytes += len(data)
            buckets.setdefault(int(now * 2), 0)
            buckets[int(now * 2)] += len(data)
        wpid, status = os.waitpid(pid, os.WNOHANG)
        if wpid == pid:
            # drain
            for _ in range(200):
                r, _, _ = select.select([master], [], [], 0.02)
                if not r:
                    break
                try:
                    d = os.read(master, 1 << 16)
                except OSError:
                    break
                if not d:
                    break
                out.write(d)
                total_bytes += len(d)
            exit_status = status
            break

    out.close()
    try:
        os.waitpid(pid, 0)
    except ChildProcessError:
        pass
    os.close(master)

    meta = {
        "name": a.name,
        "cmd": cmd,
        "pty_size": f"{COLS}x{ROWS}",
        "resized_to": f"{RESIZE_COLS}x{RESIZE_ROWS}",
        "wall_sec": round(time.time() - t0, 3),
        "total_bytes": total_bytes,
        "keys": key_sends,
        "samples": samples,
        "exit_status": exit_status,
        "raw": raw_path,
    }
    if samples:
        hz = os.sysconf("SC_CLK_TCK")
        span = samples[-1]["t"] - samples[0]["t"]
        dticks = samples[-1]["cpu_ticks"] - samples[0]["cpu_ticks"]
        meta["cpu_pct_mean"] = round(100.0 * (dticks / hz) / span, 2) if span else None
        meta["cpu_sec_total"] = round(samples[-1]["cpu_ticks"] / hz, 3)
        meta["rss_kb_max"] = max(s["rss_kb"] for s in samples)
        meta["rss_kb_last"] = samples[-1]["rss_kb"]
        meta["threads_max"] = max(s["threads"] for s in samples)
    with open(meta_path, "w") as f:
        json.dump(meta, f, indent=2)
    print(json.dumps({k: v for k, v in meta.items()
                      if k not in ("samples", "keys")}, indent=2))


if __name__ == "__main__":
    main()
