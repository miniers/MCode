---
name: design-mockup
description: Use when designing UI or interface mockups; produce interactive, high-fidelity HTML mockups reusing the project's real design tokens, without ASCII wireframes; use mermaid code blocks for architecture diagrams.
---

# High-Fidelity Design Mockups

1. Do not ask about decisions you can make yourself. For choices that are easier to evaluate visually, render options A, B, and C side by side in the same mockup and mark the recommended option, call `preview_open`, list the open decisions and your recommendation in your reply, and end the turn without using the question tool. Only use the question tool before drafting when you cannot draw without an answer first; give 2 to 4 options, put the recommended option first, and label it "(Recommended)".
2. Wrap each open decision rendered side by side in a container with `data-mc-choice="Plain-language question"`; give each option's outer element `data-mc-option="A"` (`B`, `C`, and so on); add `data-mc-recommended` to the recommended option. The preview adds a select button in the top-right corner of each option, pre-selects the recommended option, and sends back the chosen version for each question when finalized; do not draw your own "Choose this" buttons inside the mockup, and do not nest `data-mc-choice`:
   ```html
   <div data-mc-choice="How should the title appear?">
     <div data-mc-option="A" data-mc-recommended>...</div>
     <div data-mc-option="B">...</div>
   </div>
   ```
3. Write questions and options in plain language so anyone without a design or engineering background understands them at a glance:
   - Write each question as something the user would ask, such as "How many lines should each list item show?", not terms like "information hierarchy" or "interaction paradigm".
   - Write option labels as the visible outcome, such as "Title only", not implementation approaches or jargon.
   - Write each option description in one sentence stating what changes in the UI if chosen.
   - Keep jargon, acronyms, and component names out of questions and options; when unavoidable, explain in parentheses what it looks like on screen.
   - Ask one thing per question, in one short sentence (under 30 Chinese characters or 15 English words).
4. Do not draw ASCII wireframes. Write UI mockups as HTML files under `.mcode/design/<topic>.html` (this directory is untracked by git), one file per proposal; place multiple states or viewports of the same proposal side by side in the same file. Keep every version the user has reviewed:
   - After user feedback, write the revision to a new file in the same directory, `<topic>-v2.html` (then `-v3`, and so on), and leave the earlier file unchanged. Edit in place only for fixes made before the user has seen that version.
   - In the revision's `<head>`, name the file it was revised from: `<meta name="mc-parent" content="<topic>.html">`.
   - Keep the question text and option names of decisions that are still open unchanged; the preview uses them to restore the user's picks in the new version.
   - When the design is finalized, report the latest version's path unless the user names an earlier one.
5. Look for the project's real design tokens first: CSS variable files, Tailwind config, theme files, or component library styles. Link them with a relative `<link>` when possible, or copy exact values verbatim when linking is not possible; never invent colors, font sizes, spacing, or radii. When the project has no tokens, define a centralized set of CSS variables at the top of the file:
   - Translate the requirement into English keywords (product type plus 2 to 4 characteristic words), call the `design_system` tool, place the returned CSS variables at the top of the file, and follow the style, fonts, and practices to avoid.
   - When the tool is unavailable, use `grep` under `references/design-data/` by exact product type (check `products.csv` first, then `colors.csv` and `ui-reasoning.csv` by product type name); do not read entire tables.
   - Specify font names followed by system fallbacks (such as `system-ui, -apple-system, sans-serif`); do not use `@import` or remote font links.
   - When the project already has design tokens, ignore these fallback datasets and use only the project's tokens.
6. Write interactions in vanilla JS inside a `<script>` tag in the same file (expand/collapse, selection, hover, state switching). Do not reference external CDNs or remote fonts, and do not make network requests (the preview CSP blocks them); use inline SVGs for icons.
7. Before opening the preview, self-check the mockup item by item against `references/ux-checklist.md` in the same directory and fix any issues first; if the checklist conflicts with other rules in this skill, this skill takes precedence.
8. After writing or updating the file, call mcode's `preview_open` tool to open the mockup (calling `preview_open` on the same file after an edit refreshes the preview). When the tool is unavailable, include the file path in backticks in your reply so the user can click to preview it. The user can circle elements with annotations to send back revision feedback.
9. Use ```mermaid code blocks for architecture diagrams, flowcharts, and state machines; do not draw ASCII box diagrams.
