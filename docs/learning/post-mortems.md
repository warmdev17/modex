# Engineering Post-Mortems

> Human-authored case studies distilled from hard bugs in `WORKPLAN.json` (`error_log`). AI reviews only — never ghostwrites.

## Template

```markdown
## YYYY-MM-DD — <Short Incident / Bug Title>

- **Symptom:** What failed in production/CI/device and what evidence surfaced it.
- **Root Cause:** Exact underlying mechanism (race, protocol edge case, state desync, resource leak).
- **Fix:** Concrete code/architecture change and verification proof (`-race`, regression test, live probe).
- **Lesson Learned:** Durable design heuristic to prevent the same class of bug next time.
```

<!-- Add your own entries below this line. Good starters waiting in WORKPLAN.json error_log:
     - OpenCode primary agent switch leaving stale session.model (PR #67)
     - Zombie SSH attach lease outlasting JSch dead-socket detection (PR #61)
     - Go CI timing races in TestACPQuestionChild & ServeEvents (PR #64) -->
