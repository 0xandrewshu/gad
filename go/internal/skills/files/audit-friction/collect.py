#!/usr/bin/env python3
"""Collect the evidence for /audit-friction from gad's database. Read-only.

  collect.py counts  --since 2026-12-09 [--until 2026-12-13]   the numbers, and the blockers behind each one
  collect.py threads --since ... [--only sent_back,dropped]    the flagged blockers in full, with their threads
  collect.py replies --since ...                               agent replies that may name an edit nobody made
  collect.py requests --since ...                              requests, what they drafted and how they ended

Times are UTC. --since is included, --until isn't. The lists are candidates: read each one before counting it.
"""

import argparse
import collections
import json
import os
import re
import sqlite3
import sys

# Commands that write a blocker for an agent gad started (claude -p), not for a session someone runs.
GAD_RUNS = {"serve", "agent changes", "requests carry out"}
# The actor of the user's own comments and answers: "user" on the page; --user changes it.
USER = "user"
# What gad writes when the user sends a question back with no note (unclear in go/internal/mdplan/question.go).
NO_NOTE = "the question is unclear"
LEFT_UNDONE = re.compile(
    r"should (be (changed|rewritten|updated|replaced|dropped)|update|change)|needs? (rewriting|to (be|replace|update))"
    r"|still (describes?|says?|has|have|follows?)|out of date|older than"
    r"|(haven't|didn't|doesn't|can't|cannot) (update|updated|change|edit)|tell an agent|in a terminal",
    re.I,
)


def connect(path):
    if not os.path.isfile(path):
        sys.exit(f"collect.py: no database at {path}: give --db (gad config show prints db.path)")
    db = sqlite3.connect(f"file:{path}?mode=ro", uri=True)
    db.row_factory = sqlite3.Row
    return db


def load(db):
    """Every question and action, each with its thread, what it said when it was filed, and who filed it."""
    blockers = [
        dict(r)
        for r in db.execute(
            """select b.*, p.slug plan, r.slug request from blockers b
               left join plans p on p.id = b.plan_id left join requests r on r.id = b.request_id
               where b.kind in ('user_question', 'user_action') order by b.created_at"""
        )
    ]
    threads = collections.defaultdict(list)
    for c in db.execute("select * from comments where blocker_id is not null order by created_at, id"):
        threads[c["blocker_id"]].append(dict(c))
    filed = {}
    for r in db.execute(
        """select i.row_id, i.row, c.command from change_items i join changes c on c.id = i.change_id
           where i.entity = 'blockers' and i.op = 'create' order by i.id"""
    ):
        filed.setdefault(r["row_id"], (json.loads(r["row"]), r["command"]))
    for b in blockers:
        row, command = filed.get(b["id"], (b, None))
        b["ref"] = f"{b['plan']}:{b['slug']}" if b["plan"] else f"requests/{b['request']}:{b['slug']}"
        b["filed_title"], b["filed_body"] = row["title"], row.get("body") or ""
        b["by"] = "gad run" if b["request_id"] or command in GAD_RUNS else "session"
        b["thread"] = threads[b["id"]]
    return blockers


def decisions(body):
    """How many sets of options a body has. An Example repeats the letters, so it's cut out first."""
    body = re.split(r"^Example:", body, flags=re.M)[0]
    return len(re.findall(r"^\s*- \**A\b", body, flags=re.M))


def flags(blockers, since, until):
    """Blockers by kind of friction, from what happened between since and until."""
    inside = lambda t: t is not None and since <= t < until
    out = collections.OrderedDict(
        (k, []) for k in ("sent_back", "dropped", "empty_body", "many_decisions", "no_reply", "answered_again", "near_duplicate", "repeated_text")
    )
    raised, copies = [], collections.defaultdict(set)
    for b in blockers:
        said = [c for c in b["thread"] if inside(c["created_at"])]
        if any(c["kind"] == "send_back" for c in said):
            out["sent_back"].append(b)
        if b["status"] == "dropped" and inside(b["resolved_at"] or b["updated_at"]):
            out["dropped"].append(b)
        if inside(b["created_at"]):
            if not b["filed_body"].strip():
                out["empty_body"].append(b)
            if decisions(b["filed_body"]) > 1:
                out["many_decisions"].append(b)
            raised.append(b)
        for one, two in zip(b["thread"], b["thread"][1:]):  # a comment of theirs, and then they wrote again
            if one["actor"] == two["actor"] == USER and one["kind"] == "comment" and inside(two["created_at"]):
                out["no_reply"].append(b)
                break
        answers = [c["created_at"] for c in b["thread"] if c["kind"] == "answer" and c["actor"] == USER]
        if any(inside(at) for at in answers[1:]):  # the one before it may be from before the period
            out["answered_again"].append(b)
        for c in said:
            if c["actor"] != USER and c["kind"] == "comment":
                for part in c["body"].split("\n\n"):
                    if len(part) > 60:
                        copies[part].add(b["id"])
    # Two follow-ups that gad's runs filed in one plan within a minute: often the same question twice.
    last = {}
    for b in raised:
        if not any(c["kind"] == "raised" for c in b["thread"]):
            continue
        raiser = next(c["session"] for c in b["thread"] if c["kind"] == "raised")
        before = last.get(b["plan_id"])
        if before and before[1] != raiser and seconds(b["created_at"]) - seconds(before[0]["created_at"]) <= 60:
            out["near_duplicate"] += [before[0], b]
        last[b["plan_id"]] = (b, raiser)
    noisy = set().union(*[ids for ids in copies.values() if len(ids) >= 3])
    out["repeated_text"] = [b for b in blockers if b["id"] in noisy]
    return out


def seconds(stamp):
    from datetime import datetime

    return datetime.fromisoformat(stamp[:19]).timestamp()


def counts(blockers, since, until):
    inside = lambda t: t is not None and since <= t < until
    new = [b for b in blockers if inside(b["created_at"])]
    said = [c for b in blockers for c in b["thread"] if inside(c["created_at"])]
    back = [c for c in said if c["kind"] == "send_back"]
    reviews = [c for c in said if c["kind"] == "review"]
    matched = scored = 0
    for b in blockers:
        pick = re.search(r"^\**Recommendation:\**\s*\**([A-Z])\b", b["body"] or "", flags=re.M)
        if b["kind"] == "user_question" and b["status"] == "done" and pick and b["outcome"] and inside(b["resolved_at"]):
            scored += 1
            matched += re.match(r"([A-Z]):", b["outcome"] or "") is not None and b["outcome"][0] == pick[1]
    found = flags(blockers, since, until)
    rows = [
        ("questions and actions filed", len(new)),
        ("  by agents gad ran", sum(b["by"] == "gad run" for b in new)),
        ("  by other sessions", sum(b["by"] == "session" for b in new)),
        ("  follow-ups raised by a review", sum(any(c["kind"] == "raised" for c in b["thread"]) for b in new)),
        ("send-backs", len(back)),
        ("  with no note of the user's", sum(NO_NOTE in c["body"] for c in back)),
        ("reviews of an answer", len(reviews)),
        ("  that found a concern", sum(c["verdict"] == "concern" for c in reviews)),
        ("recommendation picked, of those with one", f"{matched} of {scored}"),
    ]
    return rows + [(f"blockers: {k}", len({b["id"] for b in v})) for k, v in found.items()], found


def show(b, limit):
    print(f"\n## {b['ref']} ({b['kind']}, {b['status']}, filed {b['created_at'][:16]} by a {b['by']})")
    print(f"Title: {b['filed_title']}\n{clip(b['filed_body'], limit) or '[no body]'}")
    if (b["title"], b["body"] or "") != (b["filed_title"], b["filed_body"]):
        print(f"\n[Reworded since] Title: {b['title']}\n{clip(b['body'] or '', limit)}")
    for c in b["thread"]:
        verdict = f" {c['verdict']}" if c["verdict"] else ""
        print(f"\n--- {c['created_at'][:19]} {c['actor']} {c['kind']}{verdict}\n{clip(c['body'], limit)}")
    if b["outcome"]:
        print(f"\nOutcome: {clip(b['outcome'], limit)}")


def clip(text, limit):
    return text if len(text) <= limit else text[:limit] + " […]"


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("what", choices=("counts", "threads", "replies", "requests"))
    ap.add_argument("--since", required=True)
    ap.add_argument("--until", default="9999")
    ap.add_argument("--only", help="threads: only these lists of counts, split by commas")
    ap.add_argument("--limit", type=int, help="the most characters of each text (default 1500; for threads, all of it)")
    ap.add_argument("--user", default="user", help="the actor of the user's own comments and answers (default user, as the page writes it)")
    ap.add_argument("--db", default=os.path.expanduser("~/.config/gad/gad.db"))
    a = ap.parse_args()
    global USER
    USER = a.user
    if a.limit is None:
        a.limit = sys.maxsize if a.what == "threads" else 1500
    db = connect(a.db)
    inside = lambda t: t is not None and a.since <= t < a.until

    if a.what == "requests":
        for r in db.execute("select * from requests order by created_at"):
            if not (inside(r["created_at"]) or inside(r["finished_at"])):
                continue
            drafts = json.loads(r["proposal"] or "{}").get("changes") or []
            print(f"\n## requests/{r['slug']} ({r['kind']}, {r['status']}) {r['title']}")
            print(f"Asked {r['created_at'][:16]} by {r['actor']}, finished {str(r['finished_at'])[:16]}, changes drafted: {len(drafts)}")
            if r["body"]:
                print(clip(r["body"], a.limit))
            if r["error"]:
                print(f"Error: {r['error']}")
            steps = 0
            for c in db.execute("select * from comments where request_id = ? order by created_at, id", (r["id"],)):
                if c["kind"] == "step":
                    steps += 1
                    continue
                print(f"--- {c['created_at'][:19]} {c['actor']} {c['kind']} {c['verdict'] or ''}\n{clip(c['body'], a.limit)}")
            print(f"[{steps} steps left out]")
        return

    blockers = load(db)
    if a.what == "replies":
        n = 0
        for b in blockers:
            for c in b["thread"]:
                if c["actor"] == USER or c["kind"] not in ("review", "rewrite", "comment") or not c["started_at"] or not inside(c["created_at"]):
                    continue
                n += 1
                if LEFT_UNDONE.search(c["body"]):
                    print(f"\n- {b['ref']} {c['created_at'][:16]} {c['kind']}\n{clip(c['body'], a.limit)}")
        print(f"\n{n} replies by agents gad ran in all; the ones above are candidates")
        return

    rows, found = counts(blockers, a.since, a.until)
    if a.what == "counts":
        for name, n in rows:
            print(f"{name:<44} {n}")
        for name, bs in found.items():
            if bs:
                print(f"\n{name}:")
                for b in {b["id"]: b for b in bs}.values():
                    print(f"  {b['ref']} [{b['by']}, {b['status']}] {b['filed_title'][:90]}")
        return
    names = a.only.split(",") if a.only else list(found)
    if bad := [n for n in names if n not in found]:
        sys.exit(f"collect.py: no list {bad[0]!r}; there are {', '.join(found)}")
    for b in {b["id"]: b for n in names for b in found[n]}.values():
        show(b, a.limit)


if __name__ == "__main__":
    main()
