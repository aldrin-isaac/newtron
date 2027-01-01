# Documentation Editing Guidelines

Principles for writing and editing newtron project documentation, captured from the HLD, LLD, HOWTO, API reference, DESIGN_PRINCIPLES, and GUIDE rewrites (March–April 2026).

**Scope key:** Each guideline is tagged with the document types it applies to. The tag alone decides whether a guideline applies to a document.

| Tag | Applies to |
|-----|-----------|
| ALL | Every prose document in the project, of any type, whether or not another row names it |
| DESIGN | The three principles documents: `newtron-foundation-patterns.md`, `DESIGN_PRINCIPLES.md`, `DESIGN_PRINCIPLES_NEWTRON.md` (§47 says how the three differ) |
| HLD | High-Level Designs |
| LLD | Low-Level Design, Device LLD |
| HLD+LLD | HLDs and LLDs |
| DESIGN+HLD | The three principles documents and HLDs |
| HOWTO | Operational guides (howto.md) |
| README | Project and package READMEs |
| API | HTTP API reference (api.md) |
| API+LLD | API references and LLDs |
| GUIDE | Onboarding/kickstart guides (using-claude-with-newtron.md) |

**One exception to the tags: `newtron-foundation-patterns.md`.** It is the owner's own statement and is changed only on the owner's word (§47). No guideline here is a reason to edit it. An editor who finds that it breaks a guideline, or that a statement in it is no longer true, reports that to the owner and leaves the file as it is.

**The pipeline architecture document** (`docs/newtron/unified-pipeline-architecture.md`) is not an HLD. It holds rules that agents act on, and it traces them at function level. Its traces are how it states its rules: what happens, in what order, and through which entry point are all rules, whether they appear in prose or as a line of a trace. The test for a trace line that no longer matches the code is whether any of those three has changed. If none has — a function was renamed, a signature changed, a helper was extracted or inlined — the line is a stale description and is corrected like any other. If one has, it is a difference between a rule and the code, and the trace is never rewritten to match the code. The ALL guidelines apply to it, and so do two parts of the DESIGN guidelines: §11's way of recording a rule the code does not meet, and §47's "exactness outranks force".

**When the guidelines do not settle a case.** If two guidelines give different answers for the edit in front of you, or none gives one, do not pick. Make the smaller change, and report the collision or the gap with the case that showed it ([`ai-instructions.md` §28](ai-instructions.md)).

**Section numbers.** A bare `§N` or `#N` in this file is a guideline of this file. A section of any other document is written with the document's name, except inside a quoted example, where the number belongs to the document being quoted.

### Quality tiers

The tier describes a document's register. It is not a rule: no guideline is switched on, off or relaxed by it, and the tags alone decide what applies.

| Document type | Quality tier | Notes |
|---------------|-------------|-------|
| DESIGN_PRINCIPLES | Highest | "The heart of newtron." Every sentence earns its place. |
| HLDs | High | Explain the shape of the system; motivate every structural choice. |
| RCAs | High | The reader needs to understand *why* the failure happened, not just *what*. |
| GUIDEs | High | Orient both readers (human and AI); every sentence either orients or points to an authoritative doc. |
| DESIGN_PRINCIPLES_NEWTRON | Standard | A reference: code names, tables and "State today". Precision over eloquence; every name checked against the code. |
| LLDs | Standard | Precision over eloquence; method signatures matter more than prose. |
| HOWTOs | Standard | Clarity and correctness; step-by-step accuracy over narrative arc. |
| README | Standard | Concise orientation; don't over-explain. |
| API | Standard | Route, method, params, response, example. |
| CLAUDE.md | Standard | A derivative (§43): brief, exact, and cited. |

`newtron-foundation-patterns.md` has no tier: it is not edited under these guidelines (above).

## 1. Examples Must Be Type-Valid — ALL

If you show a JSON spec with `service_type: "routed"`, every other field must be valid for that type. Don't mix features from different service types to make a richer example — use the correct type that actually supports those features.

**Bad:** `service_type: "routed"` with `ipvpn: "customer-vpn"` (ipvpn requires evpn-routed or evpn-irb)
**Good:** `service_type: "evpn-routed"` with `ipvpn: "customer-vpn"`

This applies to all examples: JSON specs, CONFIG_DB entries, CLI commands, code snippets. Every example is a testable claim about the system.

HOWTOs are especially vulnerable — they accumulate examples over time, and a schema change can silently invalidate dozens of snippets.

## 2. Precision Before Readability — ALL

When simplifying or restructuring for clarity, verify that the simplified version is still technically correct. Restructuring introduces semantic errors that are invisible to the writer because the new prose "reads well."

If an example needs to be simpler, simplify by removing fields — not by changing types or mixing incompatible features.

## 3. Architecture Diagrams Show Relationships, Not Just Boxes — HLD

Containment (networkEntity owns the NodeActor cache), data flow direction (Network Layer → Node Layer via `Connect()`), and ownership (who holds what reference) must be visible in the diagram. Parallel boxes with no connecting lines misrepresent the architecture.

When drawing a diagram, ask:
- Which component creates/owns which?
- What references does each component hold?
- What is the data flow direction between components?
- Are there two paths that converge? Show where they meet.

## 4. Each Concept Explained Exactly Once — ALL

Pick the canonical section for a concept and explain it there. Every other section references it, never re-explains it. A glossary may define terms tersely but should not duplicate the prose explanation.

When the same concept appears in multiple sections with slightly different nuance, none is authoritative and the reader cannot tell which to trust.

This is especially critical in DESIGN_PRINCIPLES, where a concept like "delivery guarantees" might naturally belong in the thesis (why it matters), the enforcement contract (how the pipeline ensures it), and the delivery section (the ChangeSet mechanics). The concept is explained once — in the section that owns the mechanism. Other sections compress the idea to a one-sentence claim with a forward or back reference. The reader should never think "you told me this already." Triple coverage is the specific failure mode: a concept explained in three places because each place "needs" it. The reader's patience is finite; respect it.

HOWTOs and READMEs may restate concepts for self-containment, but should link to the canonical explanation and never contradict it.

## 5. HLD Covers What and Why; LLD Covers How and What Fields — HLD+LLD

| Belongs in HLD | Belongs in LLD |
|----------------|----------------|
| Component responsibilities | CONFIG_DB table schemas and key formats |
| Design decisions and trade-offs | Extended field lists (BGP_GLOBALS, BGP_NEIGHBOR_AF) |
| Object hierarchy and relationships | Full CLI command tree with all flags |
| Service types and their requirements | QoS CONFIG_DB derivation tables |
| Verification tiers and ownership | Permission level tables |
| Actor model and dispatch patterns | SSH tunnel implementation details |

The HLD should let a reader understand the system's architecture without ever mentioning a CONFIG_DB field name (except in examples that illustrate the spec→config translation).

**HOWTO** covers neither what/why nor how/what-fields — it covers **when and in what order**. Operational procedures, step sequences, troubleshooting flows.

**README** covers **what this is and how to get started** — what the project does, why it exists (including the goal of lowering the barrier to SONiC adoption), installation, first run, pointer to further docs.

## 6. End-to-End Walkthrough Ties It Together — HLD+LLD

After presenting architecture, layers, and types separately, trace one concrete operation through the entire stack. This is where the reader verifies their mental model matches reality.

A good walkthrough:
- Starts from user action (CLI command)
- Shows every layer the request passes through
- Names the actual functions/methods called
- Shows the final effect (Redis write)
- Shows the response path back to the user

Include both a write path (device operation) and a read path (spec query) to show how the two actor types differ.

The HLD walkthrough names layers and responsibilities. The LLD walkthrough names functions and data types.

## 7. Audit After Rewrite — ALL

After any major doc restructure, run a precision audit against the code. Check:
- Every example's field combinations against the type system
- URL patterns against actual route registration
- Method signatures against actual code
- Lifecycle sequences (Lock→fn→Commit→Save→Unlock) against implementation
- Claims about which component owns what against actual struct fields

Restructuring moves content between sections and rewrites prose. Both operations introduce semantic drift that the writer doesn't notice because they're focused on structure.

HOWTOs need auditing too — CLI flag names, command syntax, and step sequences all drift when the code changes.

## 8. Reference Sections Need Context, Not Just Headers — LLD

A section header followed immediately by a type definition tells the reader nothing about when, where, or why that type appears. Every group of type definitions, route tables, or schema entries needs one sentence connecting it to the rest of the system.

**Bad:** `### 3.3 Resource Views` → `type VLANStatusEntry struct {`
**Good:** `### 3.3 Resource Views` → "Returned by the node read endpoints in §4.5." → `type VLANStatusEntry struct {`

This applies to all reference material: types, routes, CONFIG_DB tables, CLI commands. The sentence answers "where does this fit?" so the reader isn't left cross-referencing manually.

HLDs rarely have this problem (they're narrative-driven). HOWTOs rarely have reference sections. This is primarily an LLD concern.

## 9. Cross-Reference Between Sections — LLD

When types and the routes/endpoints that use them live in separate sections, explicitly link them. The reader shouldn't have to guess which request type belongs to which endpoint.

- Type sections should say which endpoint sections use them ("Used as request bodies for §4.6")
- Endpoint sections should say which type sections define their contracts ("Request/response types from §3.6–3.7")

A document with correct content but no cross-references forces the reader to hold the whole structure in their head. Cross-references let them navigate.

HLDs connect concepts through narrative flow. LLDs need explicit cross-references because their sections are self-contained reference entries.

## 10. Worked Examples Tie Implementation Sections Together — LLD

An LLD can list every type signature, every route, every CONFIG_DB table, and still fail to explain how the pieces connect. A worked example that traces one concrete operation through every layer — from HTTP request to Redis write to JSON response — is the single most valuable addition.

A good worked example:
- Picks a simple, representative operation (CreateVLAN, not ApplyService)
- Shows the exact function calls at each layer, not just the layer names
- Shows data transformation (JSON body → Go struct → Entry → Redis HSET → WriteResult → JSON response)
- Annotates each step with what it does and why

The worked example is where the reader verifies that their mental model of the architecture (from the HLD) matches the actual mechanics (in the LLD).

HLDs have walkthroughs (§6) but at the architecture level, not the function-call level. HOWTOs have step sequences but at the user-action level, not the implementation level. The LLD worked example operates at the code level.

## 11. Document What Is, Not What's Intended — ALL

When code defines types, constants, or interfaces that aren't wired up yet, the document must state the current enforcement status. Describing intended behavior as current behavior is a lie that readers will trust and act on.

**Bad:** "Write permissions checked per-operation." (when no auth middleware exists)
**Good:** "Permission types are defined for future enforcement. The server has no authentication middleware — it is designed for trusted-network deployment."

Separate "exists in code" from "enforced at runtime." If a permission system has types but no enforcement, say both things.

The principles documents are where this is easiest to get wrong, because a principle states what is intended. A difference between a rule and the code is written down in two places: `DESIGN_PRINCIPLES_NEWTRON.md` says what the code does, under **State today** in the section for that rule, and `DESIGN_PRINCIPLES.md` says plainly, beside the rule, that it is not yet met. The reference carries the detail; whatever `DESIGN_PRINCIPLES.md` says beyond the plain statement must be kept in step with it (§46). A rule with a difference and neither statement reads as working code. These status notes are not the re-explanation §4 forbids.

- **Where the pipeline architecture document states the rule,** in prose or in a trace, it carries its own statement beside that place — whether it is the rule's only home or a principle states the same rule too.
- **Where one of these statements exists and another does not,** the difference is already recorded. An agent whose task covers a document that lacks its statement first checks in the code that the difference is still there, then adds the statement; nothing is reported. If the difference is gone, the statement that remains is the stale one, and it is handled as a "State today" note that is no longer true (below). Any other agent leaves it, including an agent whose task covers only a document that already has it.
- **In the reference, what decides is the kind of difference, not the kind of sentence.** When a sentence, a list item or a table cell no longer matches the code, ask what moved in the code.
  - *Only what things are called in the code* — a function, a constant or a file was renamed or moved, and the system does what it did. Correct the text. This also covers a table of names that is missing an entry. A key the system writes to a device is not a name in this sense: a changed key is a change in what the system does.
  - *What the system does* — what happens, what is refused, in what order, to which rows, under which keys, with what values. Do not rewrite the text to match the code, even where the same sentence also carries a code name. Treat it as a rule the code does not meet. Check whether `DESIGN_PRINCIPLES.md` or `newtron-foundation-patterns.md` states the same rule: start with the principle the section's first line names, and with any other sections it names, then search `DESIGN_PRINCIPLES.md` for the rule itself. If one does, this is an ordinary difference between that rule and the code. If none does, the reference section is the rule's only home, and the statement is written once, under **State today** in that section.
  - *A "State today" note that is no longer true.* Read the code first. If the gap the note records has closed, remove the note. If the code now does something the note does not say — the gap has widened, or moved — that is a new difference nothing records: write it down and report it, as below. A note is never just reworded to match the code without that check.
  - *A step for working in the code* ("when adding an operation: …"). A name in it that changed is corrected. A step that the code's own operations do not follow is not weakened to fit them: the editor cannot tell whether the step or the code is right. Leave it and report.
  - *If you cannot tell which it is,* it is the second.
- **Operator-facing documents say what works today** — HOWTOs and API references. Where a rule asks for behaviour the code does not yet have, they describe the code as it is, and may add that the rule asks otherwise, with a citation. An agent whose task is to edit one corrects a sentence that promises behaviour the code does not have; it does not leave it standing until the gap is closed. The rule is untouched.
- **In an HLD or an LLD,** a present-tense account of the code that has gone stale is corrected the same way. A sentence that states a requirement on the design or the code ("the server must never hold the lock across a call") is not: the editor cannot tell from the text whether the sentence or the code is right. Report it and change neither ([`ai-instructions.md` §20](ai-instructions.md), "When a sentence fits neither kind cleanly").
- **None of this holds a sentence against a change the owner asked for.** When the task is itself the change in behaviour, the text that described the old behaviour is brought up to date as [`ai-instructions.md` §20](ai-instructions.md) says, and a rule in a rule document is rewritten only in the owner's words.

An agent whose task is to edit one of the documents where such a difference is written down — `DESIGN_PRINCIPLES.md`, the reference, or the pipeline architecture document — and who comes upon a difference that nothing records, does three things:

1. Verifies it in the code — reads the function concerned, not a search result ([`ai-instructions.md` §26](ai-instructions.md)).
2. Writes the statement that belongs in each document its task covers, and no other. An agent editing only the reference writes the "State today" entry and leaves `DESIGN_PRINCIPLES.md` alone; the second bullet above covers the missing half. The statements say what the code does; they do not change the rule.
3. Reports the difference to the owner ([`ai-instructions.md` §28](ai-instructions.md)), who decides whether the code or the rule moves.

An agent on any other task reports the difference and writes nothing ([`ai-instructions.md` §20](ai-instructions.md)). The rule itself is never reworded to fit the code. `newtron-foundation-patterns.md` is not touched (above).

## 12. The Difference Between Good and Great Is Connective Tissue — ALL

The reference material (types, routes, schemas) doesn't change between a 7/10 and a 10/10 document. What changes is:
- Intro paragraphs that give the reader a mental model before the details
- Context sentences that say where each piece fits
- Cross-references between sections
- Worked examples that trace one operation end-to-end
- Honest status notes for unfinished features

The content is always the same. The 10/10 version just tells you how to read it.

This applies to every document type, but manifests differently:
- **HLD:** intro paragraph before each architecture section
- **LLD:** context sentence before each type/route group
- **HOWTO:** each procedure needs all five: (1) why you'd do this, (2) preconditions, (3) step sequence with commands, (4) example output, (5) what can go wrong. A section that shows a command without output or context is a stub, not a procedure. See also §25.
- **README:** "what problem this solves" before installation steps

A structurally correct document with thin sections is not a 7/10 that needs polish — it's a 5/10 that's missing content. Structure without depth is an outline, not documentation.

## 13. Architecture Changes Require Full Rewrites, Not Patches — ALL

When the fundamental mental model changes — direct SSH connections become HTTP API calls, a monolith splits into client/server, a synchronous flow becomes async — patching the existing document produces inconsistent text. The old assumptions leak through in verb choices ("connect to the device"), data flow descriptions ("the CLI reads CONFIG_DB"), and implicit context ("the Node object holds an SSH session").

Start from scratch. Gather ground truth from source code, write the new document against reality, then audit. Patching is appropriate for incremental changes (new flag, renamed field). It is not appropriate when the document's mental model is wrong.

Signs you need a full rewrite rather than patches:
- The subject of most sentences has changed (CLI → server, Node → client)
- The data flow direction has reversed or gained a hop
- More than half the examples need updating
- You keep finding "just one more" stale assumption as you patch

**"Start from scratch" means rewrite the prose, not discard the content.** When the architecture changes (direct → client/server), the framing changes but operations survive. Precondition tables, step-by-step sequences, troubleshooting recipes, worked workflows, CLI output examples — these are independent of the connection model. `vrf add-neighbor` still takes the same arguments and has the same auto-derivation rules whether the CLI talks SSH or HTTP.

Before writing a single line, inventory the existing document's operational content:
- Count subsections per major section
- Count precondition tables, worked examples, troubleshooting entries
- Count CLI commands shown and CLI output examples
- List the end-to-end workflows

The rewrite must match or exceed these counts. A rewrite that produces a correct skeleton with half the operational depth removed is worse than the stale original — the stale original at least contains the knowledge operators need. Getting the architecture diagram right is the easy part; preserving operational depth under a new mental model is the actual work.

## 14. Section Order Follows Operational Frequency — HOWTO

Arrange sections by how often users need them, not by architectural hierarchy or alphabetical order. In a HOWTO, the most common operation goes first. Users scan the table of contents to find what they need — the thing they need most should be near the top.

For newtron: services are the primary entry point (most users run `service apply` far more than `vlan create`), so Services comes before the building blocks (Interface, VLAN, VRF) that services create automatically. Building blocks come before advanced topics (ACL, QoS, Filters). Troubleshooting and reference material go last.

This ordering also teaches the right mental model: "services are the high-level operation; VLANs and VRFs are implementation details you rarely manage directly."

HLDs and LLDs follow architectural dependency order (define X before using X). HOWTOs follow frequency order (show what users do most, first).

## 15. Unenforced Features Must Not Appear in HOWTO Examples — HOWTO

Guideline #11 says to separate "exists in code" from "enforced at runtime." For HOWTOs, the rule is stronger: **don't show unenforced features at all.** Users copy examples verbatim. A `network.json` example with `"permissions": {...}` will be pasted into real configs, and when the permissions have no effect, the user blames themselves rather than the documentation.

An LLD may document unenforced types with honest status notes ("defined for future enforcement; no auth middleware exists"). A HOWTO must not — it shows only what works today.

**Bad (HOWTO):**
```json
{
  "permissions": { "admin": "readwrite", "operator": "read" },
  "nodes": { ... }
}
```

**Good (HOWTO):** Omit `permissions` entirely. If users ask, point them to the LLD's honest status note.

This is not about hiding features — it's about not teaching users to rely on things that don't work. The HOWTO is a trust contract: "if you follow these steps, this outcome will happen."

## 16. Exhaustive Listing Is the Enemy of Clarity — API

When multiple endpoints follow the same pattern (list/show pairs, CRUD families), state the pattern once and put the instances in a table. Expand only the endpoints with distinctive behavior.

**Bad:** Twenty identical sections that each say "List all X" / "Show a single X" with the same path parameter table, the same status codes, the same response shape.

**Good:** One paragraph explaining the list/show contract, one table mapping resource → path → response type, then expanded entries only for endpoints that break the pattern (host-connection returns 404 for switches, route-policy returns `[]string` not full objects).

The reader who skims a 20-endpoint section learns nothing from any individual entry. The reader who scans a table sees all 20 at once and spots the pattern immediately.

## 17. Audit Catches What Self-Review Cannot — ALL

The writer's mental model of the code is unreliable. During the API reference write, the author projected "what the endpoint should return" rather than "what the handler actually returns." A code-side audit caught three semantic errors that survived careful writing and self-review:

- A "neighbor" endpoint was documented as returning ARP/NDP entries, but actually calls `CheckBGPSessions`
- A `CleanupSummary` type was documented as returned by the cleanup endpoint, but the handler discards it
- A delete endpoint was documented as returning 404, but the error type maps to 500

**Rule:** After writing or rewriting a document, or a whole numbered section of one, that makes claims about code behavior, dispatch a separate audit that reads both the document and the source files side by side. For an edit smaller than a section, check each claim you wrote against the code yourself. One case overrides the size test: after a schema or API change (renamed fields, new types, changed CLI flags), CLAUDE.md's Documentation Freshness Protocol applies to every document touched, whatever the size of the edit. The auditor must have the source code open — not just the document and a memory of the code. Self-review is not a substitute.

## 18. One Example Response Teaches More Than Ten Type Tables — API

A type table (`| field | type | description |`) tells you what fields exist. An example response tells you what the data actually looks like — nesting, realistic values, which fields are populated vs empty, array cardinality.

Every "important" endpoint (the ones users call most, or the ones with complex response shapes) should have at least one example response. "Important" means: service apply (WriteResult with verification), health check (nested checks), BGP status (neighbor array), composite generate/deliver.

Type tables are reference material. Example responses are teaching material. You need both.

## 19. Forward References Need Reverse Cross-References — API+LLD

When an endpoint section says "Response: `WriteResult` (see §14)," the Types Reference section for `WriteResult` should say "Returned by: §8 Node Write Operations, §12 Interface Operations." Without the reverse link, a reader who lands in the Types Reference (from search, from a link) cannot navigate back to the endpoints that produce that type.

This applies to any document with separate "usage" and "definition" sections — LLD type definitions should link back to the code sections that use them, API type definitions should link back to the endpoints that return them.

## 20. API Reference Is a Fourth Document Type — ALL

The API reference is not an LLD appendix or a HOWTO variant. It occupies its own position in the documentation hierarchy:

| Document | Answers | Reader's goal |
|----------|---------|---------------|
| HLD | What and why | Understand architecture |
| LLD | How and what fields | Read/modify the code |
| HOWTO | When and in what order | Operate the system via CLI |
| API | What endpoint, what params, what response | Write an HTTP client |

An API reference that reads like an LLD (too much internal detail) or a HOWTO (too much procedural context) fails its reader. The API reader wants: route, method, parameters, request body, response shape, status codes, and one example. They do not want: why the actor model exists, how the SSH connection is cached, or what CONFIG_DB tables are written.

The API reference should include a workflow section (in `api.md`, "Typical Workflow") that shows the operational sequence — but this is the API's equivalent of a HOWTO's "getting started," not a replacement for the per-endpoint reference.

## 21. "Array of X" Is a Precision Failure — API

When a response is documented as "Array of `FooDetail`", the reader doesn't know: Is it an array at the top level? Wrapped in `data`? Can it be empty? What order? What's the cardinality — always N, at most 1, unbounded?

**Bad:** "Response: Array of `VLANStatusEntry`"

**Good:** Either show an example response (which answers all questions visually) or specify: "Response: `data` contains an array of `VLANStatusEntry`, one per VLAN on the device. Empty array if no VLANs configured. Ordered by VLAN ID."

For high-frequency endpoints, an example response is strictly better than prose — it's unambiguous and faster to read. For low-frequency endpoints, the brief prose is sufficient.

## 22. Framework Docs: Mechanism First, Inventory Second — HLD

When documenting a framework (test runner, plugin system, patch framework), explain the mechanism — how it works, what users can build with it — before listing the shipped instances. Built-in topologies, suites, patches, and plugins are *examples* of the mechanism, not the mechanism itself.

Structure: §mechanism (YAML schema, action vocabulary, extension points) → §built-in instances (shipped suites, bundled plugins). This way, when the inventory changes, only the examples section is stale. When the document conflates mechanism and inventory, every addition or removal reads like an architecture change.

**Test:** If someone deleted all the built-in suites, would the document still explain how to write one from scratch? If not, the mechanism section is incomplete.

## 23. CLI Output Mockups Must Match Actual Format — HOWTO

When showing example terminal output (status tables, command responses, error messages), derive the format from the formatting code — don't compose it from memory. Guideline #1 covers JSON/YAML examples, but CLI output mockups are a different failure mode: they look plausible, read well, and are never type-checked.

During the newtrun HOWTO rewrite, the `newtrun status` example was missing a `STEPS` column. The mockup had been composed from memory rather than from the actual table header in `cmd_status.go`. It looked correct on casual reading.

**Rule:** Read the formatting code (table headers, `fmt.Sprintf` patterns, `PauseError.Error()` messages) before writing example output. Check:
- Table column names and order
- Field alignment and padding
- Error message text (including what variables are interpolated)
- Status values (the exact strings, not paraphrases)

If the command is runnable, run it and paste. If not (e.g., the output depends on a deployed topology), read the code that formats it.

## 24. Avoid Embedding Counts That Drift — ALL

Don't write "56 actions" or "20 scenarios" in prose unless the number is stable and verifiable. Embedded counts become stale silently — unlike wrong field names (which break copy-paste), wrong counts merely erode trust.

During the newtrun HOWTO rewrite, "56 actions" was accurate for `StepAction` constants but wrong for `newtrun actions` output (55 — one action had no metadata entry). The number looked authoritative, invited no verification, and would have been wrong the moment someone added or removed an action.

**Rule:** Prefer "all actions" or "use `newtrun actions` for the full list" over embedding a specific number. If a count adds genuine value (e.g., "5 built-in health checks" in an architecture discussion), pin it to the source: "5 built-in health checks (see `health_ops.go`)" so a future editor knows where to verify. A count that introduces a list in the same passage ("three things follow:") is pinned by the list.

## 25. HOWTO Sections Must Be Operationally Complete — HOWTO

A HOWTO section that shows a command without context is a stub. Every noun section (Service, VLAN, VRF, ACL, QoS, etc.) must include:

1. **Why you'd use this** — one sentence situating the operation ("VRFs isolate routing tables per customer; use them when services need separate forwarding domains").
2. **Read operations** — list, show, status commands with example output.
3. **Write operations** — every mutating command with flags, example invocation, and example output (both dry-run and execute).
4. **Preconditions** — what must be true before the operation succeeds ("interface must exist and not be a LAG member"). Precondition tables are ideal.
5. **Operational sequences** — when operations must happen in a specific order, show the full sequence as a worked workflow (create VRF → add interfaces → add neighbors → bind IP-VPN).
6. **What can go wrong** — common precondition failures and their fixes, or a pointer to the Troubleshooting section.

Sections that document many subcommands (VRF has 13, ACL has 9) need proportional depth — not one example each, but enough that an operator can use every subcommand from the HOWTO alone without reading source code.

**Completeness test:** Can an operator who has never used newtron complete the operation described in this section using only the HOWTO? If they need to guess flag names, operation order, or preconditions, the section is incomplete.

This guideline interacts with #13 (rewrites): when rewriting a HOWTO for an architecture change, inventory the existing section depths first. A VRF section that went from 14 subsections to 8, or an ACL section that went from 9 to 4, has lost operational content regardless of whether the new architecture is correct. The rewrite must preserve operational depth.

## 26. Rewrites Must Be Compared Against the Document They Replace — ALL

After completing a rewrite, read the committed version on the main branch side by side with the new version. For every section, paragraph, table, example, and workflow in the original, verify that the new version either:

1. **Preserves it** — the content appears in the rewrite, reframed for the new architecture.
2. **Intentionally removes it** — the content is obsolete (e.g., documents a deleted feature like `shell`). Note the removal and the reason.
3. **Supersedes it** — the rewrite covers the same ground in a better way.

If the original has content that doesn't fall into any of these three categories, the rewrite is incomplete.

This catches the specific failure mode where a rewriter treats the task as greenfield and never opens the original. Operational content that accumulated over months — precondition tables, auto-derivation rules, troubleshooting recipes, worked workflows — gets silently dropped because the rewriter didn't know it existed.

**Process:**
1. Finish the rewrite against the new architecture (per #13).
2. Run `git show main:<path>` and read the committed version end to end.
3. For each section in the original that has more depth than the rewrite, carry the content forward under the new mental model.
4. Apply all other editing guidelines (#1 type-validity, #2 precision, #11 document what is, #25 completeness) to the carried-forward content — don't preserve stale claims just because the original had them.

The goal is the best of both: the new architecture from the rewrite, the operational depth from the original.

## 27. Carry Forward Substance, Not Text — ALL

When guideline #26 requires carrying forward content from an older version, carry
the *insight* — not the paragraph. The old text was written under a different mental
model; transplanting it verbatim creates prose where two mental models coexist.

For each piece of content to preserve:
1. Identify the operational lesson it teaches (a precondition, a gotcha, a sequence)
2. Express that lesson fitted to the new architecture's capabilities and framing
3. Verify the lesson still holds under the new architecture

Sometimes the old phrasing delivers the lesson more powerfully than anything the
rewriter comes up with. When it does, keep the essence of that delivery — the
rhythm, the directness, the concrete image — and fit it to the revised architecture.
The goal is the strongest expression of the insight, not novelty for its own sake.

**Bad:** Copy-pasting main's "Lock the CONFIG_DB cache before modifying VRF" into a
document where NodeActor serialization replaced manual locking.

**Also bad:** Rewriting a sharp, concrete warning ("if you skip the save, a reboot
erases everything since last save — silently") into bland passive voice ("unsaved
changes may be lost upon reboot") because the rewriter is composing fresh prose
instead of recognizing that the original already nailed the delivery.

**Good:** The lesson is "concurrent modifications corrupt VRF state." The old text
said it vividly: "two writers to the same VRF table will silently corrupt each
other's routes." Keep that energy, fit the framing: "the server serializes VRF
operations per device; external actors (Ansible, redis-cli) are not coordinated —
two writers to the same VRF table will silently corrupt each other's routes."

The insight survives the architecture change. The best phrasing often does too.

## 28. Mockup Values Must Be Internally Consistent — HOWTO

Guideline #23 says CLI output mockups must match the actual format (columns, status strings). That's necessary but not sufficient. The **values** in mockups — port numbers, PIDs, node counts, table rows — must also be consistent across the entire document.

During the newtlab HOWTO rewrite, the first pass had switch1 at SSH port 13000 in the status mockup but at 13006 in the deploy mockup. Both were individually plausible, but they contradicted each other because they implied different topologies. Port 13000 would be correct if switch1 were the first device alphabetically (no hosts); port 13006 is correct for the 2node-ngdp topology where 6 host devices sort before the switches.

**Rule:** Pick one real topology from the codebase and derive ALL mockups from it. Run the allocation algorithm mentally (or trace the code) to get correct port numbers, node counts, PID relationships, and table row sets. Then verify that every mockup in the document is consistent with the same topology.

Specific things that must be consistent:
- **Port numbers** — trace through `SSHPortBase + i` where `i` is the sorted device index (including hosts that get coalesced)
- **Node counts** — `len(state.Nodes)` includes virtual host entries, not just QEMU processes. The deploy summary saying "(9 nodes)" must match 9 rows in the table.
- **PID relationships** — virtual hosts share the parent VM's PID (a number, not `—`). All virtual host rows must show the same PID as their parent.
- **Table completeness** — if the code iterates all `state.Nodes` without filtering, the mockup must show all nodes, not just the "interesting" ones

The difference between an 8/10 and a 10/10 HOWTO is often this: the 8/10 gets the schema right (correct columns, correct status values), the 10/10 gets the data right (consistent values, complete rows, traceable derivations).

## 29. HOWTOs Need an End-to-End Lifecycle Workflow — HOWTO

Guideline #6 says HLDs and LLDs need end-to-end walkthroughs. HOWTOs need one too, but at a different level — not tracing function calls through the code, but tracing an operator through the full lifecycle of the tool.

A HOWTO with well-structured individual sections (Deploy, Provision, Status, SSH, Destroy) can still fail the reader who asks: "what does a complete session look like?" The individual sections are reference material — correct and complete but disconnected. The end-to-end workflow is where the reader sees the pieces working together.

**Rule:** After the Quick Start (which is the 5-minute path), include an End-to-End Workflow section that:
- Uses a real topology from the codebase (not a hypothetical one)
- Shows accurate output at every step (per #23 and #28)
- Exercises the distinctive features (virtual hosts, data plane testing, status with bridge stats)
- Covers the full lifecycle: create → configure → observe → use → tear down

The Quick Start says "here's the minimum." The End-to-End Workflow says "here's the full experience." Individual sections say "here's the reference for each step." All three serve different readers at different moments.

## 30. Name the Topology Your Mockups Are Based On — HOWTO

When CLI output mockups derive from a real topology (per #28), name it. A mockup that says `✓ Deployed 2node-ngdp (9 nodes)` with no context forces the reader to wonder "why 9?" and "where did these port numbers come from?"

**Rule:** State which topology the example uses and, when relevant, explain why the numbers are what they are. Example: "The 8 virtual hosts share a single QEMU VM (hostvm-0) and thus share its SSH and console ports. Switches get their own ports (indices 6 and 7 in the sorted device list, so `ssh_port_base + 6` and `ssh_port_base + 7`)."

This serves three purposes:
1. The reader can reproduce the example by deploying the named topology
2. Unusual values (like switches not starting at port base + 0) are explained rather than mysterious
3. Future editors know which topology to check when verifying mockup accuracy

## 31. Quick Start Comes Early and Follows Dependency Order — README

A Quick Start section answers "how do I try this?" It must appear early in the document — immediately after "what does this do?" — and its steps must be dependency-ordered: build before run, start server before use CLI, deploy before provision.

When Quick Start appears after multiple conceptual sections (Architecture, Verification Model, Design Philosophy), the reader who wants to try the tool must scroll past content they don't need yet. When steps within Quick Start are unordered (CLI examples that need a running server, but server setup listed third), the reader's first experience is a failure.

**Rule:** Quick Start is the second major section — right after the introductory "what does this do?" material (which may include a "See It Work" showcase). Within Quick Start, every step either has no prerequisites or states them inline. The first thing the reader types after building should be the minimum viable setup, not the most interesting command.

**Dependency ordering applies within steps too.** If the system has a server that must be running before clients work, "start the server" is step 1 (after build), not a footnote under "HTTP API." If VM images must be installed before deploying a lab, that goes before the deploy command, not in a separate "VM images" subsection below it.

**Concrete test:** Read the Quick Start top to bottom and execute each command in order. If any command fails because a prerequisite was described later in the document, the ordering is wrong.

## 32. Diagrams Are Rendered from Source, Never Hand-Drawn — ALL

ASCII diagrams in documentation must be generated from a source file using Graph::Easy, not drawn by hand. Hand-drawn diagrams have misaligned lines, inconsistent box sizes, and break silently when edited.

**Workflow:**

1. Create a source file in `docs/diagrams/`: DOT (e.g., `system-overview.dot`), or Graph::Easy's native syntax (`.ge`) when DOT cannot express the layout
2. Render with Graph::Easy:
   ```
   PERL5LIB=~/perl5/lib/perl5 ~/perl5/bin/graph-easy --from=dot --boxart < docs/diagrams/system-overview.dot
   ```
3. Paste the rendered output into the markdown document
4. Commit both the source file and the updated markdown

Install Graph::Easy with `make tools` (works on Linux and macOS — requires Perl, which ships with both).

**Box padding convention:** Control box size with whitespace in DOT node names. `\n` adds vertical padding, spaces add horizontal padding. Use `\n\n` at the end for symmetric bottom padding:

```dot
"\n  Label  \n\n"     // 2-space horizontal padding, 1-line top + bottom padding
"\n  Long Name  \n\n" // same pattern, wider box
```

**Layout control:** Graph::Easy supports DOT attributes for layout:
- `rankdir=TB` (top-to-bottom) or `rankdir=LR` (left-to-right) for overall direction
- `{ rank=same; "A"; "B" }` to force nodes onto the same row
- Edge port hints via Graph::Easy attributes (`start:`, `end:`) when default routing is unclear

**Rules:**
- Every diagram in markdown must have a corresponding source file (`.dot` or `.ge`) in `docs/diagrams/`
- Never hand-edit rendered output — if the layout is wrong, fix the source file and re-render
- Words in boxes and on edge labels must have at least 3 characters of clearance from the nearest box edge

## 33. Metaphors Must Be Domain-Accurate, Not Just Evocative — HLD+LLD

A metaphor that sounds good but builds the wrong mental model is worse than no metaphor at all — the reader walks away confident in an understanding that will mislead them.

The test: does the metaphor help the reader *reason* about the actual system, or does it just make the prose more interesting? If the analogy breaks down the moment the reader pushes on it, it weakens rather than strengthens.

**Bad:** "newtron's validation layer is the compiler." A compiler *transforms* source code into executable output. Validation doesn't transform anything — it *rejects* invalid input. The reader who internalizes "compiler" will expect transformation semantics that don't exist.

**Bad:** "In programming, the function is the atomic unit of computation. In networking, the interface is the atomic unit of service." The parallel structure is pleasing, but functions compose (you call one from another); interfaces are attachment points (you bind services to them). The analogy is shallow — it matches on "atomic unit" but diverges on every other axis.

**Good:** "Terraform owns its state file. Kubernetes owns its etcd. They can be reconcilers because they are the sole writer." This is contrast, not analogy — it establishes what newtron is *not* by showing systems that occupy a different position. The reader's existing knowledge of Terraform/K8s builds the correct mental model of why newtron's approach differs.

**Good:** "CONFIG_DB is a flat key-value store, but its consumers are not." This reveals hidden structure — the reader already knows Redis is flat, and the sentence reframes their understanding by pointing at the daemons that impose invisible structure on top.

Guideline #2 (precision before readability) covers factual accuracy. This guideline covers *analogical* accuracy — ensuring that metaphors, analogies, and cross-domain comparisons build the right mental model, not just an appealing one.

## 34. Overloaded Terms Must Be Disambiguated — ALL

When a term has different meanings depending on context, every occurrence must be qualified so the reader never has to guess which meaning is intended.

The most common offender in this project is "CLI":

| Bare term | Possible meanings | Qualified forms |
|-----------|-------------------|-----------------|
| CLI | newtron's CLI tool, SONiC device CLI (`show vlan`, `config interface`) | "newtron CLI", "SONiC CLI" |
| shell | the operator's local shell, a remote SSH session to a device, a container shell | "device shell", "local shell" |
| config | CONFIG_DB entries, YAML spec files, newtron server configuration | "CONFIG_DB entries", "spec files", "server config" |
| API | the newtron engine's HTTP API (inside newt-server), SONiC REST API, SAI API | "newtron API", "SONiC REST API", "SAI API" |
| configDB | The device's Redis CONFIG_DB (DB 4), newtron's intent-derived typed view rebuilt from intent replay | For the Redis store on the device: "device CONFIG_DB", "Redis CONFIG_DB" or "actual configuration". For what newtron computes the device should hold: "projection", "expected state" or "expected configuration" |
| node | A SONiC device (VM or switch), the `Node` Go struct, a DAG vertex | "device" or "switch" (physical), "`Node`" (Go struct), "DAG node" or "intent node" (graph) |
| interface | A network port (Ethernet0), the `Interface` Go struct, a Go behavioral contract | "network interface" or "port" (physical), "`Interface`" (Go struct), "Go interface" (contract) |
| intent | What the operator wants the network to do, the definitions in the spec files that write it down, a `NEWTRON_INTENT` CONFIG_DB record | "intent" alone only for what the operator wants; "intent specification" or "spec" (the spec files); "deployed intent" or "intent record" (the records on a device) |
| service | A newtron service spec + lifecycle, a SONiC daemon / systemd unit | "newtron service" or "service spec", "SONiC service" or "daemon" |
| pipeline | The newtron write/read/export/delivery/verification pipeline, a Redis MULTI/EXEC batch | "write pipeline" / "delivery pipeline" (architecture), "Redis pipeline" (wire protocol) |
| validation | YANG schema validation (rejects invalid entries), precondition checks (rejects invalid state), newtrun step field validation (rejects invalid YAML) | "schema validation", "precondition check", "step validation" |
| state | STATE_DB (Redis DB 6), newtrun run state (`state.json`), device CONFIG_DB contents | "STATE_DB", "run state" or "suite state", "device state" or "CONFIG_DB state" |
| composite | A composite operation (an operation composed of primitives — ApplyService, SetupDevice), the projection's whole-device delivery mechanism (`ReplaceAll`) | "composite operation" (orchestration), "full reconcile" (delivery via `ReplaceAll`) |
| rebuild | Rebuilding a switch (bringing it back to t0), recomputing the projection in memory | "rebuild of the switch" or "rebuild of the device"; "projection rebuild" or "recomputing the projection" |
| profile | Device identity (`NodeSpec`), a QoS spec, a WRED CONFIG_DB entry | "node spec", "QoS policy", "WRED profile" |
| lock | Device distributed lock (Redis SETNX in STATE_DB), newtrun suite lock (PID file) | "device lock", "suite lock" |
| port | A network interface (Ethernet0), an SSH/TCP management port number | "network port" or "data port", "SSH port" or "management port" |

**Rule:** Qualify an overloaded term wherever a reader could take it in another of the table's meanings. Where the sentence around it leaves only one meaning possible ("apply a service to Ethernet0"), the bare word stands. Any qualified form that removes the doubt is acceptable, whether or not the table lists it, and the forms the table lists for one meaning are interchangeable. When in doubt, qualify.

**Test:** For every bare overloaded term in a document, ask: "if the reader's mental model is SONiC-first (not newtron-first), which meaning would they assume?" If the answer differs from the intended meaning, the term needs qualification.

This is not pedantry — it is a prerequisite for precision (#2). A sentence like "the CLI reads CONFIG_DB" is factually different depending on whether "CLI" means newtron (which reads via Redis over SSH tunnel) or SONiC (which reads via `sonic-cfggen` or `redis-cli` locally). The reader who assumes the wrong meaning builds the wrong mental model, and no amount of subsequent precision can fix a wrong foundation.

The `configDB` overloading is especially dangerous because newtron has two co-existing representations: the device's Redis CONFIG_DB (the actual store on a SONiC device, accessible via the SSH tunnel) and newtron's projection (the typed view rebuilt from intent replay, which serves as the decision substrate for all newtron logic). In online mode, both exist and drift detection compares them. In offline (topology) mode, only the projection exists. "configDB contains the device state" is true in different ways depending on which is meant — one is the wire-protocol Redis hash; the other is newtron's intent-derived view. The qualified forms in the table's configDB row prevent the reader from assuming one when the other is meant.

## 35. Lead with Universal Truths, Not Feature Descriptions — HLD

The strongest openings in design documents state something true *beyond* the system being described — a principle from the domain itself — before showing how the system embodies it. This draws the reader in by connecting to their existing experience rather than asking them to learn a new system's vocabulary first.

**Flat:** "newtron validates every CONFIG_DB entry against a YANG-derived schema before writing it to Redis."

**Illuminating:** "CONFIG_DB is a database without a schema. Redis accepts anything — misspelled field names, out-of-range values, entries that reference tables that don't exist. Nothing rejects the write. The daemons downstream discover the problem — minutes later, as a silent failure, a crash, or an unrecoverable state."

The first version describes a feature. The second describes the *problem in the domain* that makes the feature necessary. A reader who has never used newtron learns something from the second version — about Redis, about SONiC's architecture, about the failure mode that any CONFIG_DB tool must handle. The feature description follows naturally once the problem is felt.

**Anchor abstractions in the reader's world.** When the insight requires an abstraction the reader doesn't yet have ("The Node unifies intent and reality in one object"), arrive at it through the reader's experience rather than the author's vocabulary. Every NOS separates candidate config from running config; every NOS has bugs where they diverge. Start there — in something the network engineer has lived — then generalize to the Node concept. An insight that arrives through the reader's experience lands harder than one that arrives through the author's terminology.

This applies primarily to design documents and architecture sections. API references and HOWTOs should lead with what the reader needs to do, not why it matters philosophically — the design document already made that case.

## 36. Write from Conviction, Not Summary — HLD

Design prose has two voices: the voice of someone who *built* the system and is sharing hard-won lessons, and the voice of someone *reporting* on what was built. The first earns trust; the second reads like documentation.

**Summary voice:** "We learned that reverse operations are important for preventing orphaned CONFIG_DB entries."

**Conviction voice:** "A configuration database without reverse operations only accumulates. State grows monotonically. Given enough operations over enough time, the device becomes unknowable — crusted with orphaned entries that no one remembers creating and no tool knows how to remove."

The summary tells the reader *that* something matters. The conviction shows them *why* — through concrete consequences that make the principle feel inevitable rather than chosen.

This is distinct from guideline #27 (carry forward substance, not text), which is about preserving insight during rewrites. This guideline is about *generating* the conviction in the first place — writing as someone who has lived through the failure mode, not someone cataloguing the system's properties.

Signs of summary voice that should be revised:
- "We found that..." / "We learned that..." / "It turned out that..."
- Leading with the solution rather than the problem it solves
- Describing what the system does without explaining why the alternative fails
- Passive constructions that distance the writer from the claim ("it was decided that...")

## 37. No Fourth-Wall Breaks — DESIGN+HLD

Never reference the document's own structure as a transition. Each section must
stand on its own conviction — not lean on the reader's memory of a previous section
or preview of a later one.

**Bad:** "The opening described the structural problem." "As mentioned in the
previous section..." "This section will show..."

**Good:** A pointer to a place: a specific section by number, forward or back,
carrying at most a one-sentence claim ("§15 details the symmetric teardown
mechanism", "expected state is re-derived on every projection rebuild (§21)"),
or, within one section, "above", "below" or "at the end of this section". This
is navigation, and it is exactly what §4 asks for when a section needs an idea
that another section owns.

The distinction is between pointing and narrating. A pointer says "go here for
this." A sentence that recounts the document — what the opening said, what the
reader has just read, what this section is about to do — is narration, and it
signals that the section cannot make its case on its own. If a document's third
section depends on its opening to make sense, that section is incomplete.

Two places are exempt: the front matter before a document's first numbered
section, which may say how the document is organized, and the paragraph that
opens a Part (§38), which may say what the Part covers and how it relates to
the Parts around it.

**Test:** Delete every sentence that references "the opening," "the previous
section," or "as we discussed." If the section still makes its argument, the
references were padding. If it doesn't, the section needs to be rewritten to
stand alone.

## 38. Structural Consistency — ALL

If sections end with `---` separators, *every* section ends with one. If
subsections use `###`, no subsection uses `**bold text**` as a heading substitute.

Inconsistency in structure signals inconsistency in thought. The reader should
never wonder "is this a subsection or just bold text?" or "did the author forget
the separator?"

Rules:
- **Separators**: pick a pattern and enforce it everywhere within a document.
  `DESIGN_PRINCIPLES.md` uses `---` after every numbered section, no exceptions.
  `DESIGN_PRINCIPLES_NEWTRON.md` separates its Parts, not its sections.
- **Heading levels**: `##` for numbered sections, `###` for subsections within
  a numbered section or within an unnumbered top-level section. Never use
  `**bold**` as a heading substitute. A heading substitute is a bold line that
  titles several paragraphs after it. Two things are not heading substitutes
  and are kept as they are: a fixed field label that recurs from section to
  section (`**In newtron.**`, `**State today.**`, `**Rule:**`, `**Test:**`,
  `**Bad:**`, `**Good:**`), and a bold lead-in ending in a colon that
  introduces the single list or block directly below it.
- **Parts**: a Part is any top-level (`#`) heading that groups numbered
  sections, whatever it is called and at whichever level of grouping. Every Part
  heading is preceded by `---` and a blank line. A Part may open with a
  paragraph saying what it covers.
- **Consistent formatting of lists, tables, and code blocks** within a document.
  If one table uses `|` alignment, all tables do.

## 39. Ground Abstractions Before Identifying Them — DESIGN

When a document identifies an abstraction with the thing it represents — "The
Node *is* the device," "The ChangeSet *is* the preview" — the reader must know
it's an abstraction first. Otherwise the identification is taken literally and
builds the wrong mental model.

A network engineer who reads "The Node *is* the device" pictures a switch in a
rack. When the document later says "An offline Node builds desired state," they
think "an unplugged switch builds desired state" — which is nonsensical. One
grounding clause before the identification — "a software object that represents
a device, not the device itself" — prevents the conflation.

**Rule:** Before any sentence that identifies a software abstraction with a
physical or domain entity (X *is* Y), establish that X is a representation of Y,
not Y itself. One grounding, placed before the first identification, is
sufficient — the reader carries it forward. Repeating it deflates the rhetorical
force of the identification language.

**Test:** Read the identification sentence as if you've never seen the codebase.
Does "The Node *is* the device" sound like the Node is literally a switch? If
yes, ground the abstraction first.

## 40. Bridge Project Vocabulary to Industry Vocabulary — DESIGN+HLD

When a project gives a specific meaning to a general industry term, define the
mapping explicitly on first use. The reader arrives with their own definition;
the document must intercept it before they read further under a false assumption.

newtron's "Provisioning" means specifically a build — full-device
replacement, Day-1. But a reader from the industry might use "provisioning" to
mean anything from deploying a VM to applying a service to configuring a
circuit. Without the bridge, they apply their own definition and get confused
when the document treats provisioning and operations as a strict binary.

**Rule:** On first use of a project-specific term that overloads an industry
term, add a brief parenthetical or em-dash clause that maps to industry
vocabulary. The mapping is subordinate to the definition — the reader sees the
project's term first, then the bridge to their world.

**Good:** "**Provisioning** — Day-1, build provisioning — is an operation where
intent replaces what the device holds in the tables the system owns." The bridge
also ties the word to the owner's own term for the same thing, a *build* (§47).

**Bad:** Defining "Provisioning" without mentioning Day-1, then using it 40
more times, leaving the reader to guess whether it means the same thing they
think it means.

Where industry has a standard framing that triangulates the reader (Day-0 /
Day-1 / Day-2), use it. The reader who knows Day-0 is outside newtron's scope,
Day-1 is Provisioning, and Day-2 is Operations has three reference points — not
just one definition to remember.

## 41. Audit Overloaded Terms Throughout — ALL

When a single word carries both a project-specific meaning and a general
meaning, auditing the definition site is not enough. Every occurrence in the
document must be checked — the word may have slipped back to its general meaning
in a sentence written before the specific definition was established.

During the DESIGN_PRINCIPLES review, "provisioning" was precisely defined in
that document's §1 (a build: full-device replacement). But in its §15, a sentence read "if
an orchestrator provisions three interfaces" — using "provisions" to mean
"applies services to," contradicting the definition in its §1. The definition was
correct; a downstream usage was not.

**Process:**
1. Define the term precisely in its canonical section.
2. Grep for every occurrence in the document.
3. For each occurrence, ask: is this using the project-specific meaning? If not,
   replace with the correct term or qualify it.
4. Pay special attention to sentences written before the definition was
   tightened — they are the most likely to use the word loosely.

**Test:** A reader who ctrl-F's the term should find it used consistently. If
occurrence #3 means something different from occurrence #27, the document has a
silent contradiction.

**Cross-doc mechanical procedure:** When a concept is renamed across the
whole project (not just within one document), the grep above misses
paragraphs that re-state the old concept under a synonym (e.g., "between
services", "engine-to-engine calls", "service-to-service identities" after
renaming "inter-service" → "operator-to-server"). The mechanical
counterpart to this editorial discipline lives in
[`ai-instructions.md` §5](ai-instructions.md#5-clean-code-honest-names--impl)
under "Concept renames need synonym enumeration, not just verbatim grep."
Apply both when the rename crosses the project boundary.

## 42. Terminology Changes Must Be Scoped to Purpose — ALL

A terminology change in one document does not automatically propagate to all
documents and code. Different contexts may use the same concept for different
purposes, and the old term may be the correct one in its original context.

DESIGN_PRINCIPLES names the Node's states by its relation to a device ("offline",
"connected", "actuated"), where older text said "physical mode" / "abstract
mode", because the thesis is about intent (inherently offline) being actualized
on a device. This framing serves the document's purpose —
explaining *why* the Node unifies intent and reality. But in Go code comments
and implementation docs, "abstract Node" is the correct term — it describes the
*representation* (an abstraction of a physical device), not a mode of operation.
The conceptual distinction between a device and its abstract representation is
the point in implementation context; the online/offline framing is the point in
thesis context.

**Rule:** A terminology change reaches the documents the task names, and no
others. Before carrying it further on your own, ask: does the new term serve
that context's purpose better than the old one? A thesis document explains
*why*; implementation docs explain *what* and *how*. The same concept may need
different names in different contexts because the reader is asking a different
question. Where a task names documents broadly ("in the docs") and the new term
is wrong for one document's purpose, leave that document as it is and say so.

**Three cases, told apart by what the task says.**

- **A rename retires a name from the project.** The task says the concept is
  now called something else *in the code as well as the documents*. The old name
  goes everywhere, and [`ai-instructions.md` §5](ai-instructions.md) governs:
  zero surviving occurrences.
- **A document takes a term for its readers.** The task says to use a term in a
  document, or in the documents, and says nothing of the code. Replace the word
  in the documents named, and leave the code and the other documents as they
  are — with one exception: a derivative (§43) that quotes a sentence you
  changed is updated to match its source. If the code uses the displaced word
  as its name for the thing, the two are then different names for one concept,
  and that is allowed when the mapping is written down in one place: for
  newtron, the "Names used here" paragraph of `DESIGN_PRINCIPLES_NEWTRON.md`.
  Add the mapping there if it is missing. This arrangement is the *declared
  pair* that `ai-instructions.md` §13 allows.
- **Nothing was asked.** An editor who merely notices two words for one thing
  does not replace either. The interchangeable forms §34 lists are not a
  defect; any other pair is reported.

When a task says "use X instead of Y" and does not say whether the code's name
changes, it does not: that is the second case.

**Signs of overcorrection:**
- Code comments that say "offline Node" where the reader needs to understand
  it's an *abstraction* of a physical device
- Implementation docs that use a thesis word for a state where the reader
  needs to understand the Node is *connected* to Redis
- Renaming function names or API symbols to match thesis vocabulary (symbols are
  stable interfaces, not prose)

## 43. Derivative Documents Reference, Never Restate — ALL

A derivative is a document whose job is to summarize or point into other
documents. There are two kinds: CLAUDE.md and the guides. This guideline binds
those and no others. A document that states its own subject and cites another
for support is not a derivative: `DESIGN_PRINCIPLES.md` is not a derivative of
`newtron-foundation-patterns.md`, and the reference is not a derivative of
`DESIGN_PRINCIPLES.md` (§47 divides those three). HOWTOs and READMEs are not
derivatives either; §4 says how far they may restate. Derivatives must cite
their source, not reproduce it.

**Why:** Restated content drifts from its source. When the source changes,
the derivative becomes a stale secondary source that contradicts the authority.
Citations cannot drift — either the target doc exists and is current, or it
doesn't. Reproductions also waste space in documents that are loaded
automatically (like CLAUDE.md), consuming budget that could be used for
original content.

**Rules:**
- A derivative states a rule; it does not reproduce the source's treatment of
  it. *Reproducing* means carrying over the source's reasons, examples,
  mechanics or history. Those stay in the source, and the derivative cites it by
  document and section number.
- **A summary of a rule is the rule itself and nothing more:** what must be done,
  in which case, and where it stops. Use the source's own sentences for it
  wherever they fit — quoting the rule is not reproduction, and rewording it is
  how it gets washed out: the summary keeps the headline and drops the case and
  the limit, and a reader who acts on the summary acts on a different rule.
- **Do not coin a short label to stand for a rule.**
- **When the rule does not fit, point.** If the rule cannot be given with its
  case and its limit — because the source needs more than a few sentences to
  state them — give the rule's name and the citation and state nothing. A pointer
  misleads no one. This matters most in CLAUDE.md, which every coding session
  loads and few sessions check against its sources.
- **Two more things a derivative may carry from a source,** each with a
  citation: a status note that a rule is not yet met in the code, in a clause;
  and a table or list of facts that its readers need at hand in every session
  (an ownership map, a list of entry points). §46 keeps both in step with their
  source.
- Original content — procedures, collaboration patterns, tracking lists, mechanical
  checks that extend a principle — belongs in the derivative if it has no canonical
  home elsewhere.
- **This guideline governs what is written or edited from now on.** A passage
  already in CLAUDE.md that carries more than it allows stays until trimming it
  is the task. Until then §46 keeps it true: when its source or the code
  changes, the passage is updated, not removed.

**Test:** For every paragraph, ask: "does this content have a canonical home in
another document?" If no, it belongs here. If yes, it must be one of four
things, with a citation: the rule alone in the source's words, a pointer, a
status note, or a table of facts needed at hand. Then, for each
rule stated: could a reader who never opens the source tell which cases it
covers and which it does not? If not, it is a pointer's job.

## 44. Dual-Audience Structure — GUIDE

When a guide serves two distinct readers (e.g., a human operator and an AI
assistant), structure the document with clearly separated parts — not interleaved
advice. Each reader should be able to read their part end-to-end without
filtering out content meant for the other.

**Rules:**
- Separate parts with clear headings that name the audience ("For the Human,"
  "For Claude Code").
- Both parts should cover the same categories of work so the human knows what
  Claude was told, and Claude knows what the human was told.
- Cross-references between parts are encouraged ("the human section covers
  what to watch for; the AI section covers the mechanical checks").
- Shared context (doc hierarchy, project structure) goes in an introduction
  before the split, not duplicated in both parts.

## 45. Anti-Patterns Are Earned, Not Hypothetical — GUIDE

When documenting anti-patterns or "what to watch for," every item must come
from actual experience — a real mistake that was made and corrected. Do not
invent hypothetical failure modes to fill out a list.

**Rules:**
- Each anti-pattern should be traceable to a real incident (even if the
  incident isn't described in detail).
- Prefer concrete description over abstract warning: "Claude asserted a
  function calls X without having read it" over "Claude may make unverified
  claims about code."
- If the list of real anti-patterns is short, that's fine — a short list of
  real problems is more valuable than a long list of imagined ones.

## 46. Paired Documents Change Together — DESIGN

`DESIGN_PRINCIPLES.md` and `DESIGN_PRINCIPLES_NEWTRON.md` are a pair with a fixed
division (§47): the first states each principle, the second names the code that
carries it out and records where the code falls short. `newtron-foundation-patterns.md`
stands above both, CLAUDE.md summarizes both, and the pipeline architecture
document states some of the same rules. A change to any of them is
not complete until the others have been checked:

- **A principle changes** — its rule, or the wording of its rule → read the
  reference's section for it. The code named
  there may no longer carry the principle out. That is a difference between a
  rule and the code: write the statements of it as §11 says, in the documents
  the task covers. It is never a
  reason to soften the principle.
- **The code changes** → update the names and tables in the reference, any
  table or example in `DESIGN_PRINCIPLES.md` that lists the thing changed, and
  any trace in the pipeline architecture document that shows the code you
  changed (search each for the name of what you changed, and of what calls
  it). What "update" means depends on what moved, as §11 and the note on the
  pipeline document say: a name or a restructuring is corrected; a change in
  what the system does is not written in on the editor's own reading. If the
  change closes a recorded gap, remove every statement of it: the "State today"
  entry in the reference, every statement of it in `DESIGN_PRINCIPLES.md` (a gap
  may be stated in more than one section; search for it), any statement of it
  in the pipeline architecture document, and any note of it in CLAUDE.md. If `newtron-foundation-patterns.md` also records the gap,
  tell the owner; do not edit that file.
- **A label changes** → the reference's summary table gives every section that
  maps to the principle the same label. A different label there is a defect, not
  a judgement call.
- **A foundation pattern is added, removed, renumbered or retitled** (by the owner)
  → every line in `DESIGN_PRINCIPLES.md` that names a foundation pattern or that
  document's other headings (search for "foundation pattern"), and CLAUDE.md.
- **A principle is added.** In both documents the new section takes the next
  number at the end, and existing numbers never change. Code comments and other
  documents cite the numbers of both, often as `DESIGN_PRINCIPLES §N` without
  saying which of the two is meant, so no search finds every citation. A
  renumbering of either document is done only when the owner asks for it, as a
  task of its own.
- **CLAUDE.md** is checked in every one of these cases (§43).
- **The pipeline architecture document** is checked whenever a principle's rule,
  title or number changes. It states many of the same rules without citing a
  number, so search it for the rule's own key terms as well as for the number.
  The titles it quotes may be older than the principle's current title, so a
  search for the title alone proves nothing. What it says about a principle is not edited as part of this
  check; a disagreement between it and the principle is reported.

`pkg/conformance` enforces part of this: `TestPrinciplesCrosswalk` checks that
the mapping between the two documents exists and is complete, and
`TestEnforcementLedger` checks that each reference row names how it is enforced.
Neither checks that the two documents *agree*, and neither checks the labels —
the label check is the script in CLAUDE.md's sweep recipe.

**Test:** for every claim, label, or count that changed — in a document or in the
code a document describes — grep the other documents named above for its
counterpart. If the counterpart exists and still says the old thing, the change
is incomplete. Correct it where your own change made it untrue, or where the
task covers the document it stands in; a counterpart in a document outside the
task, made untrue by someone else's earlier change, is reported.

This is earned: an editorial pass corrected the concept doc's summary-row
wording, several principle labels, a section count, and an ownership map — and
none reached the twin until a separate audit found the divergence.

## 47. The Principles Documents Are Written for Coding Agents, in the Owner's Words — DESIGN

The three principles documents are read mostly by coding agents, which act on
what a sentence says and cannot ask what it meant. Each has one job:

| Document | Holds | Kind ([`ai-instructions.md` §20](ai-instructions.md)) |
|---|---|---|
| `newtron-foundation-patterns.md` | What newtron is for, as the owner states it | Rules |
| `DESIGN_PRINCIPLES.md` | Each principle: the rule, its reasons, its limits, and one plain sentence wherever the rule is not yet met | Rules |
| `DESIGN_PRINCIPLES_NEWTRON.md` | For each principle: the packages, functions, tables and tests that carry it out, and under **State today** the code that does not yet do it. It may also give a developer the steps for carrying a principle out in this code ("when adding an operation: …"); the principle's reasons and limits are not repeated | Mixed. What it calls things is a description, corrected when stale. What it says the system does is treated as a rule. §11 gives the test |

A name in the reference that no longer exists in the code is a defect in the
reference, never a licence to create the thing.

**Rules:**

- **`newtron-foundation-patterns.md` is changed only on the owner's word** — all of it,
  including the passages its closing section records as not the owner's. An
  addition goes in as the owner stated it, edited for grammar at most, and the
  closing section is updated to say what in the addition is not the owner's.
- **A sentence that carries the owner's statement uses the owner's terms.** A
  sentence written to carry a statement
  from `newtron-foundation-patterns.md` into a principle quotes it or uses its terms; it
  does not replace them with a neater phrase of the editor's. Words already in
  `DESIGN_PRINCIPLES.md` that differ from the owner's are replaced only when
  that is the task (§42).
- **No label stands in for a rule.** A coined name ("self-sufficient records",
  "reference-aware reverse") is not a rule: two readers expand it two ways.
  State the rule in full sentences — what must be done, in which case, and where
  it stops — and use a name only after the rule it names has been stated in the
  same document, or with a citation to where it is stated. A section title is
  such a name: the section under it states the rule.
- **Exactness outranks force.** §35 and §36 are HLD guidelines and do not apply
  to these three documents. Passages here that are written with conviction, and the
  identification sentences §39 covers ("The Node *is* the device"), are kept
  only as far as they are exact. A forceful sentence that claims more than the
  rule is a false rule, and an agent will follow it. Where the forceful version
  and the exact version differ, write the exact one (§2).
- **Every section of `DESIGN_PRINCIPLES.md` opens with its framing lines.** Every
  section has a first line in italics that places it against
  `newtron-foundation-patterns.md`: it names the foundation pattern or patterns the principle
  serves, or the cross-pattern rule it serves, or says that the principle is not a
  foundation pattern. A section labelled as a practice has a second line, which names the
  established practice it applies and, after **Narrower here**, where newtron
  applies less than the general practice does — so that an agent does not import
  the rest of the practice.
- **A new example in `DESIGN_PRINCIPLES.md` is described in words**, so that it
  still reads true after a rename. Where a name helps the reader find the thing,
  add the most durable name available: an operation's name (`create-vlan`)
  before an exported Go name, and an exported name before an unexported one.
  The reference is where code names are listed in full. Names already in the
  document are rewritten to this order only when that is the task; when one of
  them changes in the code, §46 applies.
- **An example must conform to the principle it illustrates**, and every code
  name, in either document, must exist as written. Check each against the code
  when writing it.
- **What is not decided is said to be not decided.** Where the owner has left a
  question open, the document says so in plain words. Do not fill the gap with a
  design.

Numbering is governed by §46.

**Test (for a section of `DESIGN_PRINCIPLES.md`):** give the section to a reader
who knows nothing else about newtron and ask what they would do in a concrete
case the rule covers and in one it does not. If they cannot say, or say the
wrong thing, the section is not finished.

**Test (for a section of the reference):** every name in it exists in the code,
and a reader holding the principle's section beside it can find the code that
carries the principle out, and every place it does not.
