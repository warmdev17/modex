# Modex Learning Log

> **Rule:** Every ADR and post-mortem here is written **by you**, not by AI. AI is strictly limited to reviewing, poking holes in weak reasoning, and checking technical accuracy.

## 1. Architecture Decision Records (`adr/`)

Write a short ADR (10–15 lines) right after clearing the **Design-First Gate** on any Core module. Save as `adr/NNN-short-slug.md` (copy from [adr/000-template.md](adr/000-template.md)).

```markdown
# ADR-NNN: <Short Decision Title>
Date: YYYY-MM-DD | Module: <phase/module>

## Problem
1–2 sentences: what constraint or failure forced a design choice?

## Options
- **Option A:** <approach> — <key upside / downside>
- **Option B:** <approach> — <key upside / downside>

## Decision
Chosen option and the exact reason why it beats the alternative here.

## Trade-offs
What complexity, latency, memory, or edge case you knowingly accepted (and when to revisit).
```

## 2. Production & Bug Post-Mortems (`post-mortems.md`)

Promote non-trivial bugs from `WORKPLAN.json`'s `error_log` into interview-ready case studies inside [post-mortems.md](post-mortems.md) using:
- **Symptom** — what actually broke and how you detected it.
- **Root Cause** — exact mechanism (lock ordering, protocol mismatch, lifecycle race, etc.), not surface guesswork.
- **Fix** — minimal structural fix and how you proved it (`-race`, repro test, live probe).
- **Lesson Learned** — reusable engineering rule you can defend in a senior backend interview.
