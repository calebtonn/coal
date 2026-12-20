# Phase 1 gate week

T14 in `docs/05-MVP-TASKS.md`, tracked in #49. The week runs from 2026-12-21 to 2026-12-27 on the released `coal` v0.1.1. Capture has to be on wherever I work, so the Claude Code hooks and the MCP server are installed for every project (user-wide), not only in this repo, and both run that binary. At the end, `docs/RETRO.md` reads these notes and `coal stats` and recommends continuing to Phase 2, pivoting, or stopping.

## How the week is scored

**The bar.** COAL passes if I reach for it unprompted at least five times in the seven days. Fewer than five means stop, as the README and the site say; the retro records that rather than choosing a pivot.

**What counts as one use.** A moment when I go back to work I made and COAL is how I get there, on my own initiative:

- I run `coal find`, `coal show`, `coal open`, `coal log` or `coal resume` to get back to something.
- I ask an AI tool for something I made ("find the budget thing") and it gets there through COAL.

Several commands in one sitting for the same thing are one use. The tally comes from this log alone: `coal stats` cannot settle it, because its `coal_find` count includes calls a model made on its own, and `coal find`, `show`, `open` and `log` on the command line record nothing.

**What does not count.**

- Accepting a resume line COAL showed me at session start. That is COAL reaching for me; `coal stats` counts it as acted on, and the retro reads it separately.
- A model calling COAL's tools without my asking.
- Running COAL to test or debug COAL's own behaviour. Going back to earlier COAL work through COAL, like any other project, counts.

**What pauses the week.** A data-loss or capture bug: a lost artifact, overwritten state, a resume that misses its record, a hook that blocks a session, or an event in `queue/failed` that loses something I made. I fix it, release the fix, and start a fresh seven days on the new version; the dates here, in T14 and in `STATUS.md` change with it. A hook error that loses nothing goes in the day's log and does not pause the week.

**Read alongside, not pass or fail.** Resume is acted on more often than it is ignored, and fewer than one manual merge per ten sessions (T14).

- Run `coal stats --days 7` on the evening of 2026-12-27. It counts back 168 hours from the moment it runs, not by calendar day.
- A `coal resume` launch also adds one resume line shown and, usually, one acted on. Take the `coal resume` launches out of both before reading the acted-on ratio, so my own pulls do not count as COAL's pushes.
- `coal stats` has no count of manual merges. Each day's log notes any session I had to move to the right record by hand.
- The notes under T14 say what each count means.

## Daily log

Each day: the uses that count, and three answers. Did it capture what I built? Did I find things by intent? Did it get in the way?

### 2026-12-21

Uses:

- Captured what I built:
- Found things by intent:
- Got in the way:
- Sessions moved to the right record by hand:

### 2026-12-22

Uses:

- Captured what I built:
- Found things by intent:
- Got in the way:
- Sessions moved to the right record by hand:

### 2026-12-23

Uses:

- Captured what I built:
- Found things by intent:
- Got in the way:
- Sessions moved to the right record by hand:

### 2026-12-24

Uses:

- Captured what I built:
- Found things by intent:
- Got in the way:
- Sessions moved to the right record by hand:

### 2026-12-25

Uses:

- Captured what I built:
- Found things by intent:
- Got in the way:
- Sessions moved to the right record by hand:

### 2026-12-26

Uses:

- Captured what I built:
- Found things by intent:
- Got in the way:
- Sessions moved to the right record by hand:

### 2026-12-27

Uses:

- Captured what I built:
- Found things by intent:
- Got in the way:
- Sessions moved to the right record by hand:

## Total

Uses that count: of 5 needed.

Sessions moved by hand, against the sessions `coal stats` counts:
