# Product Design Strategy: Website Intelligence & SEO Operations Platform

## 1. Product Design North Star

The product is an **Operations Tool**, not a marketing dashboard. It should feel like a high-precision instrument: reliable, transparent, and built for work.

### Design Principles
1. **Provenance First**: Never show an insight without showing the source. Users must see the "why" behind every AI recommendation.
2. **Density with Intent**: Support high-information technical views without overwhelming non-technical users. Use progressive disclosure.
3. **The "Fabric of Truth"**: Use distinct visual languages for *hard facts* (crawled data) vs. *soft interpretation* (AI analysis).
4. **Actionability Over Observation**: Every screen should answer "What do I do now?" rather than just "What happened?"
5. **CLI/UI Parity**: The CLI and UI should feel like two windows into the same engine, sharing terminology and mental models.
6. **Modular Evolution**: Design for a future where Local SEO and AI modules are "plug-ins" to the core crawl engine.

### Emotional / Trust Posture
The platform adopts a **"Quiet Authority"** posture. It avoids the hyper-energetic animations of consumer SaaS. It is calm, monochromatic by default, and uses color only to signal status, errors, or significant AI confidence levels.

---

## 2. Visual Design Language

### Color System
- **Core Neutrals**: Deep charcoal (#1A1A1A) for navigation and CLI; Slate grays (#F8F9FA to #343A40) for UI surfaces.
- **The "Truth" Palette**:
    - **Confirmed Fact**: Indigo-Blue (#3B82F6) — Cool, stable, objective.
    - **AI Interpretation**: Violet-Purple (#8B5CF6) — Distinct, high-tech, "synthetic."
    - **Action Item**: Amber (#F59E0B) — Warning/Focus, but not yet an error.
- **Status Indicators**:
    - Success: Emerald (#10B981)
    - Critical Error: Rose (#E11D48)

### Typography
- **Primary Sans**: *Inter* or *IBM Plex Sans*. Clean, highly legible at small sizes for data tables.
- **Data/Technical Mono**: *JetBrains Mono* or *IBM Plex Mono*. Used for CLI outputs, code snippets, and specific technical values (status codes, file paths) in the UI.

### Density & Spacing
- **Compact Default**: 4px grid system.
- **High Density**: Used in crawl run detail views and comparison tables.
- **Comfortable**: Used in the main dashboard and report summaries for non-technical stakeholders.

---

## 3. Information Architecture

### Top-Level Structure
1.  **Global Dashboard**: Overview of all projects, total site health, and active AI job status.
2.  **Projects**: The primary container. A project = A Site (or group of sites) + its history.
    - **Sites**: Target domains within the project.
    - **Crawl Runs**: The historical timeline of snapshots.
    - **Comparisons**: Saved diffs between specific runs.
    - **Report Packages**: Exported, immutable versions of truth for specific dates.
3.  **AI Analysis Lab**: Dedicated space for GEO analysis, credibility checks, and conversational search readiness.
4.  **Local SEO (Module)**: Modular section for rankings, listings, and reviews (hidden if inactive).
5.  **Settings & Scheduler**: Global config and automation triggers.

---

## 4. Core Workflows

### Creating a Project & Adding a Site
A streamlined modal or CLI command (`intel project create`) that defines the scope, depth of crawl, and initial AI analysis parameters.

### Monitoring a Live Crawl
A "Progress Monitor" component that mirrors the CLI output. Users see real-time status codes (200, 404, 301) streaming in, creating a sense of "the engine is working."

### Reviewing AI/GEO Analysis Safely
AI insights are never presented as "Current Status." They are presented as "Analysis on Run #124." Each insight has a **Confidence Score** and a **"View Data Source"** link that takes the user back to the raw crawl fact.

---

## 5. Key Screen Concepts

### Main Dashboard
- **Layout**: 3-column grid.
- **Left**: Project list with "Health Sparklines."
- **Center**: Active Jobs & Recent Reports.
- **Right**: "System Intelligence" feed — a hybrid of crawl errors and AI quick-wins.

### Comparison View
- **Layout**: Side-by-side split screen.
- **Interaction**: Synced scrolling.
- **Visuals**: "Diff" styling (Green additions, Red deletions) for metadata, internal links, and content changes.

---

## 6. Design System Components

- **Crawl Status Chip**: Small badge with a pulsing indicator for live runs.
- **Provenance Block**: A small footer on AI cards stating: *"Inferred from Crawl #82 using BAML/GPT-4o."*
- **Diff Panel**: A specialized text-viewer that highlights technical changes between two crawls.
- **Command Palette**: `Cmd+K` interface for power users to run crawls or jump to projects instantly.

---

## 7. CLI Design Language

The CLI is the "Source of Truth."
- **Tone**: Functional, terse, structured.
- **Output Hierarchy**:
    - `Headers`: Bold White.
    - `Facts`: Blue.
    - `AI Suggestions`: Purple (italics or distinct prefix `[AI]`).
- **Success Summaries**: Table-based summaries after a crawl finishes, identical in structure to the UI summary.

---

## 8. Content / UX Writing

- **Buttons**: Verb-first (e.g., `Start Crawl`, `Export Package`, `Run Analysis`).
- **AI Recommendation Labels**: Always use tentative language: *"AI suggests improving..."* or *"Possible Credibility Gap identified."*
- **"Confirmed" Label**: *"Crawl Fact"* or *"Observed Data."*
- **"Inferred" Label**: *"AI Interpretation"* or *"Derived Insight."*

---

## 9. AI Trust Model

**Visual Convention**:
- **Crawl Data**: Housed in standard cards with solid borders and blue accents.
- **AI Data**: Housed in cards with a subtle "mesh gradient" background or violet borders and a "Sparkle" icon.

**Wording Convention**:
- Fact: *"URL returns 404"*
- AI: *"This page may feel 'thin' to conversational search engines because..."*

---

## 10. Future-Proofing

- **Module Slotting**: The sidebar uses a "Modules" section where Local SEO can be toggled on.
- **Scalable Tables**: All data tables are built with horizontal scrolling and "Column Visibility" toggles to handle 20+ columns of technical data as more detectors are added.

---

## 11. Design System Tokens (Draft)

```json
{
  "color": {
    "brand": { "primary": "#3B82F6", "ai": "#8B5CF6" },
    "status": { "success": "#10B981", "warning": "#F59E0B", "error": "#E11D48" },
    "surface": { "base": "#FFFFFF", "muted": "#F9FAFB", "dark": "#111827" }
  },
  "spacing": { "xs": "4px", "sm": "8px", "md": "16px", "lg": "24px" },
  "radius": { "sm": "4px", "md": "8px" }
}
```

## 12. Component Inventory & Screen Map

- **Components**: Navigation, Breadcrumbs, Run History Table, Issue List, AI Recommendation Card, Comparison Diff Viewer, Export Modal, Filter Bar.
- **Screen Map**:
    - Home -> Project Dashboard -> Site Detail -> Crawl Run -> Issue Detail
    - Home -> AI Lab -> GEO Analysis Report
    - Home -> Comparisons -> Run A vs Run B
