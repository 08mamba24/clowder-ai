#!/usr/bin/env python3
"""v1 → v2 迁移 · Wave 2「记忆保真」：把 v1 plugin-host 的记忆三库原样归档成附件副本。

脚本只读打开生产库（在线 backup API 取一致快照，v1 在跑也安全，WAL 内容一并带上），
在副本上删掉「混在同一个文件里、但属于别的子系统」的表（见 EXCLUDED），VACUUM 后逐表对账，
最后写 manifest.json + manifest.md。源目录永不被写入。

验证项（任一失败则非零退出，归档目录保留供检查）：
  1. PRAGMA integrity_check
  2. 每张保留表的行数 == 删除前快照的行数
  3. 排除表确实不在归档里；剩余触发器/视图不再引用排除表
  4. 每张 FTS5 表跑 integrity-check + 一条 MATCH；每张视图 SELECT 一行

用法：
  python3 archive-memory.py --out /path/to/archive-dir [--src /path/to/plugin-host/memory]
"""
from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import os
import re
import sqlite3
import sys
from pathlib import Path

DEFAULT_SRC = Path("/Users/yuhan/cat-cafe/cat-cafe-runtime/.cat-cafe/plugin-host/memory")
DBS = ("evidence.sqlite", "event-memory.sqlite", "global_knowledge.sqlite")

# 混在记忆库文件里、但不属于记忆插件的表（证据：2026-12-25 逐表盘点，见评估文档 §8.8 与 §11）。
EXCLUDED = {
    "task_run_ledger": "host 任务运行账本（K2 结论层：只导未完结清单，见 clowder migrate export-open-items）",
    "task_run_stats": "task_run_ledger 的触发器维护的汇总表",
    "task_trajectories": "invocation 轨迹账本（K2 结论层）",
    "dynamic_task_defs": "host scheduler 定义（由 clowder migrate import-schedules 另行导入）",
    "scheduler_emissions": "host scheduler 状态",
    "scheduler_global_control": "host scheduler 状态",
    "scheduler_task_overrides": "host scheduler 状态",
    "schedule_mutation_proposals": "host scheduler 状态",
    "schedule_mutation_audit": "host scheduler 状态",
    "pack_template_defs": "host scheduler 模板",
    "f163_cohorts": "F163 实验分组",
    "f163_logs": "F163 实验日志",
    "f163_suggestions": "F163 实验状态",
    "f310_custody_cohorts": "F310 custody（K3：不搬，v1 fork 兜底）",
    "f310_custody_cohort_snapshots": "F310 custody（K3：不搬，v1 fork 兜底）",
    "approval_decision_receipt_outbox_v1": "审批回执 outbox（瞬态）",
}


def utc_now() -> str:
    return dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def mtime_utc(p: Path) -> str:
    return dt.datetime.fromtimestamp(p.stat().st_mtime, dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def sha256_of(p: Path) -> str:
    h = hashlib.sha256()
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def connect_ro(p: Path) -> sqlite3.Connection:
    conn = sqlite3.connect(f"file:{p}?mode=ro", uri=True)
    conn.execute("PRAGMA query_only=ON")
    return conn


def remove_db_files(p: Path) -> None:
    for suffix in ("", "-wal", "-shm", "-journal"):
        q = Path(str(p) + suffix)
        if q.exists():
            q.unlink()


def objects(conn: sqlite3.Connection) -> list[tuple[str, str, str]]:
    return conn.execute(
        "SELECT type, name, COALESCE(sql,'') FROM sqlite_master "
        "WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name"
    ).fetchall()


def count(conn: sqlite3.Connection, name: str) -> int:
    return conn.execute(f'SELECT count(*) FROM "{name}"').fetchone()[0]


def triggers(conn: sqlite3.Connection) -> list[tuple[str, str]]:
    return conn.execute("SELECT name, COALESCE(sql,'') FROM sqlite_master WHERE type='trigger'").fetchall()


def archive_one(src: Path, workdir: Path, out: Path, name: str) -> dict:
    raw = workdir / name
    arc = out / name
    remove_db_files(raw)
    remove_db_files(arc)

    # 1) 一致快照（源只读）
    s = connect_ro(src)
    try:
        d = sqlite3.connect(str(raw))
        try:
            s.backup(d)
        finally:
            d.close()
    finally:
        s.close()

    r = sqlite3.connect(str(raw))
    r.execute("PRAGMA query_only=ON")
    a = sqlite3.connect(str(arc))
    try:
        # 2) 副本上删表
        r.backup(a)
        before_objs = objects(r)
        before = {n: count(r, n) for k, n, _ in before_objs if k == "table"}
        dropped: dict[str, dict] = {}
        for t in sorted(EXCLUDED):
            if t in before:
                dropped[t] = {"rows": before[t], "reason": EXCLUDED[t]}
                a.execute(f'DROP TABLE IF EXISTS "{t}"')
        a.commit()
        a.execute("PRAGMA journal_mode=DELETE")
        a.execute("VACUUM")
        a.commit()

        # 3) 对账
        after_objs = objects(a)
        after_tables = {n for k, n, _ in after_objs if k == "table"}
        kept: dict[str, int] = {}
        mismatches: dict[str, dict] = {}
        for k, n, _ in before_objs:
            if k != "table" or n in EXCLUDED:
                continue
            c = count(a, n)
            kept[n] = c
            if c != before[n]:
                mismatches[n] = {"snapshot": before[n], "archive": c}
        still_present = sorted(t for t in dropped if t in after_tables)
        dangling = []
        pat = {t: re.compile(r"(?<![A-Za-z0-9_])" + re.escape(t) + r"(?![A-Za-z0-9_])") for t in dropped}
        for tn, sql in triggers(a) + [(n, s_) for k, n, s_ in after_objs if k == "view"]:
            for t, rx in pat.items():
                if rx.search(sql):
                    dangling.append({"object": tn, "references": t})
        integrity = a.execute("PRAGMA integrity_check").fetchone()[0]

        fts: dict[str, dict] = {}
        for k, n, sql in after_objs:
            if k == "table" and "USING fts5" in sql.upper():
                info: dict = {}
                try:
                    a.execute(f'INSERT INTO "{n}"("{n}", rank) VALUES(\'integrity-check\', 1)')
                    info["integrity"] = "ok"
                except sqlite3.DatabaseError as e:  # noqa: BLE001
                    info["integrity"] = f"FAIL: {e}"
                try:
                    info["matchRows"] = a.execute(f'SELECT count(*) FROM "{n}" WHERE "{n}" MATCH ?', ("的",)).fetchone()[0]
                except sqlite3.DatabaseError as e:  # noqa: BLE001
                    info["matchRows"] = f"FAIL: {e}"
                fts[n] = info

        views: dict[str, str] = {}
        for k, n, _ in after_objs:
            if k == "view":
                try:
                    a.execute(f'SELECT * FROM "{n}" LIMIT 1')
                    views[n] = "ok"
                except sqlite3.DatabaseError as e:  # noqa: BLE001
                    views[n] = f"FAIL: {e}"
    finally:
        r.close()
        a.close()
    remove_db_files(raw)
    for suffix in ("-wal", "-shm", "-journal"):  # transient files must not outlive a clean DELETE-mode close
        q = Path(str(arc) + suffix)
        if q.exists():
            q.unlink()

    checks = {
        "integrityCheck": integrity,
        "rowCountsMatch": not mismatches,
        "rowCountMismatches": mismatches,
        "excludedAbsent": not still_present,
        "excludedStillPresent": still_present,
        "noDanglingReferences": not dangling,
        "danglingReferences": dangling,
        "ftsAllOk": all(v.get("integrity") == "ok" and not str(v.get("matchRows", "")).startswith("FAIL") for v in fts.values()),
        "viewsAllOk": all(v == "ok" for v in views.values()),
    }
    checks["allPassed"] = all(v for k, v in checks.items() if k not in ("allPassed", "rowCountMismatches", "excludedStillPresent", "danglingReferences"))
    return {
        "source": str(src),
        "sourceBytes": src.stat().st_size,
        "sourceMtime": mtime_utc(src),
        "archiveBytes": arc.stat().st_size,
        "archiveMtime": mtime_utc(arc),
        "sha256": sha256_of(arc),
        "journalMode": "DELETE",
        "vacuumed": True,
        "tablesBefore": len(before),
        "kept": dict(sorted(kept.items(), key=lambda kv: -kv[1])),
        "keptCount": len(kept),
        "keptRows": sum(kept.values()),
        "excluded": dropped,
        "fts": fts,
        "views": views,
        "checks": checks,
    }


def library_instances(src: Path) -> dict:
    lib = src / "library"
    if not lib.is_dir():
        return {"path": str(lib), "entries": [], "note": "无 library/ 目录"}
    entries = []
    for d in sorted(p for p in lib.iterdir() if p.is_dir()):
        db = d / "evidence.sqlite"
        entries.append({
            "name": d.name,
            "hasEvidenceDb": db.is_file(),
            "bytes": db.stat().st_size if db.is_file() else 0,
            "mtime": mtime_utc(db) if db.is_file() else None,
        })
    total = sum(e["bytes"] for e in entries)
    return {
        "path": str(lib),
        "dirs": len(entries),
        "withEvidenceDb": sum(1 for e in entries if e["hasEvidenceDb"]),
        "evidenceBytes": total,
        "note": "per-project 独立记忆实例：归档不动（未复制，原位保留；§8.9）",
        "entries": entries,
    }


def render_md(m: dict) -> str:
    L = []
    L.append("# v1 记忆库归档清单（Wave 2 · 记忆保真）")
    L.append("")
    L.append(f"- 生成时间：{m['generatedAt']}（工具 `scripts/v1-to-v2/archive-memory.py`，SQLite {m['sqliteVersion']}）")
    L.append(f"- 来源（只读）：`{m['source']}`")
    L.append(f"- 归档目录：`{m['output']}`")
    L.append(f"- 结论：**{'全部验证通过 ✅' if m['allPassed'] else '有验证失败 ❌'}**")
    L.append(f"- library/ per-project 实例：{m['library']['dirs']} 个目录（{m['library']['withEvidenceDb']} 个带 evidence.sqlite，共 {m['library']['evidenceBytes']/1048576:.1f} MB）——{m['library']['note']}")
    L.append("")
    L.append("## 总表")
    L.append("")
    L.append("| 库 | 源大小 | 归档大小 | 保留表（行数） | 排除表 | integrity | 行数对账 | FTS | 视图 |")
    L.append("| --- | --- | --- | --- | --- | --- | --- | --- | --- |")
    for name, d in m["databases"].items():
        c = d["checks"]
        ok = lambda b: "✅" if b else "❌"
        L.append(
            f"| `{name}` | {d['sourceBytes']/1048576:.1f} MB | {d['archiveBytes']/1048576:.1f} MB | "
            f"{d['keptCount']}（{d['keptRows']:,}） | {len(d['excluded'])} | {c['integrityCheck']} | "
            f"{ok(c['rowCountsMatch'])} | {ok(c['ftsAllOk'])} | {ok(c['viewsAllOk'])} |"
        )
    L.append("")
    for name, d in m["databases"].items():
        L.append(f"## `{name}`")
        L.append("")
        L.append(f"- sha256：`{d['sha256']}`")
        L.append(f"- 源 mtime：{d['sourceMtime']}；快照前表数 {d['tablesBefore']}，保留 {d['keptCount']}，排除 {len(d['excluded'])}；journal_mode=DELETE，已 VACUUM")
        if d["excluded"]:
            L.append("")
            L.append("排除的表（不属于记忆插件）：")
            L.append("")
            L.append("| 表 | 快照时行数 | 理由 |")
            L.append("| --- | --- | --- |")
            for t, info in d["excluded"].items():
                L.append(f"| `{t}` | {info['rows']:,} | {info['reason']} |")
        L.append("")
        L.append("保留的表（按行数降序）：")
        L.append("")
        L.append("| 表 | 行数 |")
        L.append("| --- | --- |")
        for t, n in d["kept"].items():
            L.append(f"| `{t}` | {n:,} |")
        if d["fts"] or d["views"]:
            L.append("")
            for t, info in d["fts"].items():
                L.append(f"- FTS `{t}`：integrity-check {info.get('integrity')}，MATCH 样例 {info.get('matchRows')} 行")
            for t, v in d["views"].items():
                L.append(f"- 视图 `{t}`：{v}")
        L.append("")
    return "\n".join(L) + "\n"


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--src", type=Path, default=DEFAULT_SRC, help="v1 plugin-host/memory 目录（只读）")
    ap.add_argument("--out", type=Path, required=True, help="归档输出目录（不存在则创建）")
    args = ap.parse_args(argv)
    src: Path = args.src
    out: Path = args.out
    if not src.is_dir():
        print(f"source dir not found: {src}", file=sys.stderr)
        return 2
    if out.resolve() == src.resolve() or src.resolve() in out.resolve().parents:
        print("refusing: --out must not be inside --src", file=sys.stderr)
        return 2
    out.mkdir(parents=True, exist_ok=True)
    workdir = out / ".work"
    workdir.mkdir(exist_ok=True)

    manifest = {
        "tool": "scripts/v1-to-v2/archive-memory.py",
        "generatedAt": utc_now(),
        "source": str(src),
        "output": str(out),
        "sqliteVersion": sqlite3.sqlite_version,
        "excludedPolicy": "删除混在记忆库文件里、但属于 host scheduler / 任务账本 / 实验 / 审批 outbox 的表；其余原样保留",
        "library": library_instances(src),
        "databases": {},
    }
    rc = 0
    for name in DBS:
        p = src / name
        if not p.is_file():
            print(f"skip (missing): {p}", file=sys.stderr)
            continue
        print(f"archiving {name} ...", flush=True)
        d = archive_one(p, workdir, out, name)
        manifest["databases"][name] = d
        c = d["checks"]
        print(f"  kept {d['keptCount']} tables ({d['keptRows']:,} rows), excluded {len(d['excluded'])}, "
              f"{d['sourceBytes']/1048576:.1f} MB -> {d['archiveBytes']/1048576:.1f} MB, integrity={c['integrityCheck']}, "
              f"rowCountsMatch={c['rowCountsMatch']} ftsOk={c['ftsAllOk']} viewsOk={c['viewsAllOk']}", flush=True)
        if not c["allPassed"]:
            rc = 1
            print(json.dumps(c, ensure_ascii=False, indent=2), file=sys.stderr)
    manifest["allPassed"] = rc == 0 and bool(manifest["databases"])
    if not manifest["allPassed"]:
        rc = 1
    try:
        workdir.rmdir()
    except OSError:
        pass
    (out / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    (out / "manifest.md").write_text(render_md(manifest), encoding="utf-8")
    print(f"manifest: {out / 'manifest.md'}")
    print("RESULT:", "PASS" if manifest["allPassed"] else "FAIL")
    return rc


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
