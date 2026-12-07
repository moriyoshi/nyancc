#!/usr/bin/env python3
"""Per-test resident-set report for the root package's test binary.

Usage: scripts/testmem.py [-o out.tsv] TEST_BINARY [test flags...]

Runs the binary with -test.v (tests are sequential), samples VmRSS and VmHWM
of the process and its children every 0.2 s, and prints one row per top-level
test: RSS at start, peak during the test, RSS at the end, growth, seconds.
Rows are in run order (sort -t$'\t' -k3 -n -r for peak order); the process-wide peak is printed last.  Opt-in tool;
nothing in the default test path uses it.
"""
import os, subprocess, sys, tempfile, time, re

def rss(pid):
    try:
        for l in open(f"/proc/{pid}/status"):
            if l.startswith("VmRSS"): return int(l.split()[1])
    except OSError:
        pass
    return 0

def tree(pid):
    kids = []
    try:
        for t in os.listdir(f"/proc/{pid}/task"):
            kids += open(f"/proc/{pid}/task/{t}/children").read().split()
    except OSError:
        pass
    return [pid] + [k for c in kids for k in tree(int(c))]

def main():
    args = sys.argv[1:]
    out = None
    if args[:1] == ["-o"]:
        out, args = args[1], args[2:]
    log = tempfile.NamedTemporaryFile("w+b", delete=False, prefix="testmem-")
    p = subprocess.Popen([args[0], "-test.v", "-test.count=1"] + args[1:], stdout=log, stderr=subprocess.STDOUT)
    run = re.compile(rb"^=== RUN   ([^/\s]+)\s*$")
    rows, cur, pos, hwm, t0 = {}, None, 0, 0, time.time()
    f = open(log.name, "rb")
    def feed(final=False):
        nonlocal cur, pos
        f.seek(pos); data = f.read()
        nl = data.rfind(b"\n")
        if nl < 0: return
        pos += nl + 1
        for line in data[:nl].split(b"\n"):
            m = run.match(line)
            if m and (cur is None or m.group(1).decode() != cur[0]):
                if cur: rows[cur[0]] = cur
                cur = [m.group(1).decode(), s, s, s, time.time()]
    s = 0
    while p.poll() is None:
        s = sum(rss(x) for x in tree(p.pid))
        feed()
        if cur:
            cur[2] = max(cur[2], s); cur[3] = s
        hwm = max(hwm, s)
        time.sleep(0.2)
    feed()
    if cur: rows[cur[0]] = cur
    ordered = list(rows.values())  # run order
    lines = ["test\tstart_MB\tpeak_MB\tend_MB\tgrowth_MB"]
    for r in ordered:
        lines.append(f"{r[0]}\t{r[1]//1024}\t{r[2]//1024}\t{r[3]//1024}\t{(r[3]-r[1])//1024}")
    lines.append(f"PROCESS PEAK\t\t{hwm//1024}\t\t\twall {time.time()-t0:.0f}s exit {p.returncode}")
    txt = "\n".join(lines)
    print(txt)
    if out: open(out, "w").write(txt + "\n")
    os.replace(log.name, (out or "testmem") + ".log") if out else None
    sys.exit(p.returncode)
main()
