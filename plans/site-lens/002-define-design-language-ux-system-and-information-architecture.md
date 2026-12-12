# 002 - Define design language, UX system, and information architecture

## Goal

Create the product design language and IA so the CLI, admin UI, and report views feel like one coherent product rather than disconnected utilities.

## Dependencies

- Requires: 001
- Blocks: 009, 010, 011

## Scope

**In scope:**
- Design principles and trust posture
- Information architecture for CLI, admin UI, and reports
- UI states for confirmed vs inferred vs recommended outputs
- Future-proofing for AI/GEO and local SEO modules

**Out of scope:**
- Final production CSS
- Marketing website design
- Brand/logo exploration

## Checklist

- [x] Define the design north star and 5–8 design principles.
- [x] Define the top-level IA for dashboard, projects, sites, runs, comparisons, reports, AI jobs, settings, and future local modules.
- [x] Define the trust model in the UI so crawl-confirmed facts, system-detected issues, and AI-generated recommendations are visually distinct.
- [x] Define the CLI output language and hierarchy so command-line and UI experiences feel like one product.
- [x] Define the report-view language for stakeholder pages and engineering appendices.
- [x] Define how future location/listings/reviews modules can be added without cluttering the core crawl workflows.

## Tests

- [x] Review the IA and verify every core workflow from 001 has a clear home.
- [x] Review trust-model conventions and verify AI outputs cannot be mistaken for hard crawl facts.
- [x] Validate that the design system can support both dense technical views and approachable non-technical review screens.

## Completion Criteria

- [x] A design-capable LLM or product designer could execute the UI direction without major ambiguity.
- [x] The product has a coherent interaction language across CLI, admin, and reports.
- [x] The IA leaves room for later modules without forcing a redesign.

## Canonical Design System

The complete design system is now available in-repo:

```
docs/design-reference/
  website_intelligence_design_strategy.md    # North star, principles, IA, color, typography, trust model
  quiet_authority/DESIGN.md                  # Full design tokens (colors, spacing, radius, typography), component specs
  main_dashboard_website_intelligence/       # Dashboard: 3-col grid, projects, live jobs, reports, AI feed
  crawl_run_detail_live_monitor/             # Crawl monitor: CLI-style live stream, real-time issues, AI signal
  ai_analysis_lab_geo_entity_intelligence/   # AI Lab: readiness score, conversational simulator, entity table
  comparison_view_run_diff_analysis/         # Diff view: side-by-side comparison, green/red changes
  entity_detail_acme_cloud_platform_analysis/# Entity detail: deep analysis with provenance markers
  report_package_acme_corp_global_oct_12/    # Report package: dated, self-contained, stakeholder-ready
  onboarding_step_1_through_4/               # Onboarding wizard: project, engine, AI modules, review
  project_configuration_settings/            # Settings: crawl config, schedules, integrations
  crawl_scheduler_automation_control/        # Scheduler: recurring jobs, cron-like control
  local_seo_module_storefront_intelligence/  # Local SEO: modular, optional, storefront views
  alert_rules_notification_center/           # Alerts: rules, thresholds, integrations
  integration_settings_slack_webhook/        # Slack integration: webhooks, payload customization
```

Each screen directory contains `code.html` (Tailwind CSS + IBM Plex) and `screen.png` (rendered screenshot).

### Key design decisions encoded in this system

- **"Quiet Authority" posture**: Dark mode, high-density, calm — feels like a precision instrument, not a marketing dashboard
- **"Fabric of Truth" palette**: Indigo-Blue (#3B82F6) = hard crawl facts, Violet-Purple (#8B5CF6) = AI interpretation, Amber (#F59E0B) = action items
- **Provenance by default**: Every AI card has a "Source:" footer linking back to the specific crawl fact
- **Dual-font strategy**: IBM Plex Sans (UI chrome), IBM Plex Mono (technical data, CLI, status codes, file paths)
- **CLI/UI parity**: The crawl monitor screen looks like a live CLI stream; shared terminology and mental models
- **Modular evolution**: Local SEO, AI modules are toggle-able "plug-ins" in the sidebar
- **4px grid**: High-density for data tables and diff viewers, comfortable spacing for reports and dashboards
- **Elevation via tonal layers** not shadows: #1A1A1A base, #262626 surface, #343A40 raised

## Notes

- The original UI plan used the mockups in `docs/design-reference/` for the admin UI and reports. Public preview source can omit these historical assets pending rights review.
- The trust model (fact vs AI visual separation) is a locked decision — implementation must enforce it at the component level.
