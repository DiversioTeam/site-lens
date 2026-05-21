---
name: Quiet Authority
colors:
  surface: '#131313'
  surface-dim: '#131313'
  surface-bright: '#393939'
  surface-container-lowest: '#0e0e0e'
  surface-container-low: '#1c1b1b'
  surface-container: '#20201f'
  surface-container-high: '#2a2a2a'
  surface-container-highest: '#353535'
  on-surface: '#e5e2e1'
  on-surface-variant: '#c2c6d6'
  inverse-surface: '#e5e2e1'
  inverse-on-surface: '#313030'
  outline: '#8c909f'
  outline-variant: '#424754'
  surface-tint: '#adc6ff'
  primary: '#adc6ff'
  on-primary: '#002e6a'
  primary-container: '#4d8eff'
  on-primary-container: '#00285d'
  inverse-primary: '#005ac2'
  secondary: '#d0bcff'
  on-secondary: '#3c0091'
  secondary-container: '#571bc1'
  on-secondary-container: '#c4abff'
  tertiary: '#ffb95f'
  on-tertiary: '#472a00'
  tertiary-container: '#ca8100'
  on-tertiary-container: '#3e2400'
  error: '#ffb4ab'
  on-error: '#690005'
  error-container: '#93000a'
  on-error-container: '#ffdad6'
  primary-fixed: '#d8e2ff'
  primary-fixed-dim: '#adc6ff'
  on-primary-fixed: '#001a42'
  on-primary-fixed-variant: '#004395'
  secondary-fixed: '#e9ddff'
  secondary-fixed-dim: '#d0bcff'
  on-secondary-fixed: '#23005c'
  on-secondary-fixed-variant: '#5516be'
  tertiary-fixed: '#ffddb8'
  tertiary-fixed-dim: '#ffb95f'
  on-tertiary-fixed: '#2a1700'
  on-tertiary-fixed-variant: '#653e00'
  background: '#131313'
  on-background: '#e5e2e1'
  surface-variant: '#353535'
  surface-base: '#1A1A1A'
  surface-raised: '#262626'
  surface-overlay: '#343A40'
  border-subtle: '#343A40'
  text-dim: '#A1A1AA'
  success-emerald: '#10B981'
  error-rose: '#E11D48'
typography:
  headline-lg:
    fontFamily: IBM Plex Sans
    fontSize: 24px
    fontWeight: '600'
    lineHeight: 32px
  headline-md:
    fontFamily: IBM Plex Sans
    fontSize: 18px
    fontWeight: '600'
    lineHeight: 24px
  body-lg:
    fontFamily: IBM Plex Sans
    fontSize: 16px
    fontWeight: '400'
    lineHeight: 24px
  body-md:
    fontFamily: IBM Plex Sans
    fontSize: 14px
    fontWeight: '400'
    lineHeight: 20px
  body-sm:
    fontFamily: IBM Plex Sans
    fontSize: 12px
    fontWeight: '400'
    lineHeight: 16px
  mono-code:
    fontFamily: IBM Plex Mono
    fontSize: 13px
    fontWeight: '400'
    lineHeight: 20px
  mono-label:
    fontFamily: IBM Plex Mono
    fontSize: 11px
    fontWeight: '500'
    lineHeight: 14px
    letterSpacing: 0.05em
  cli-header:
    fontFamily: IBM Plex Mono
    fontSize: 14px
    fontWeight: '700'
    lineHeight: 20px
rounded:
  sm: 0.125rem
  DEFAULT: 0.25rem
  md: 0.375rem
  lg: 0.5rem
  xl: 0.75rem
  full: 9999px
spacing:
  base: 4px
  xs: 4px
  sm: 8px
  md: 16px
  lg: 24px
  xl: 48px
  gutter: 16px
  margin-mobile: 16px
  margin-desktop: 32px
---

## Brand & Style

The design system is engineered for **Quiet Authority**. It is a high-precision workbench for technical operators, prioritizing utility, provenance, and density over marketing flourishes. The aesthetic is rooted in **Minimalism** with a **Technical/Modern** lean, designed to feel like a high-end physical instrument.

The interface serves as a transparent pane between the user and their data. It avoids "delight" in favor of "clarity." The emotional response should be one of total confidence: the tool is reliable, the data is verifiable, and the distinction between raw fact and synthetic insight is never ambiguous.

**Design Principles:**
- **Data over UI:** Interface chrome should recede; data and CLI outputs should be the focal point.
- **Provenance by Default:** Every insight must visually anchor to its origin.
- **High Information Density:** Maximum data per square inch without sacrificing legibility.
- **Bifurcated Logic:** Use visual language to strictly separate "Observed Facts" from "AI Interpretations."

## Colors

The palette is bifurcated into a **Functional Dark Mode** and a **"Truth" System**. The default state is dark, reflecting the CLI-first heritage. 

### The Truth System
- **Indigo-Blue (#3B82F6):** Reserved for "Observed Facts." This color represents hard data crawled directly from the source. It is the primary anchor of truth.
- **Violet-Purple (#8B5CF6):** Reserved for "AI Interpretation." This color denotes synthetic insights, recommendations, or probabilistic data.
- **Amber (#F59E0B):** Reserved for "Action Items." This identifies non-critical warnings or tasks requiring operator attention.

### Functional Roles
- **Neutral:** The core environment uses Deep Charcoal (#1A1A1A) for the workspace and Slate Grays for layering.
- **Status:** Standard Emerald for success and Rose for critical system errors or 400/500 status codes.

## Typography

This design system uses a dual-font strategy to separate UI controls from technical data.

**IBM Plex Sans** is used for the interface architecture, dashboard summaries, and navigational elements. It provides a modern, neutral, and highly legible framework.

**IBM Plex Mono** is the "Technical Voice." It is used for all CLI outputs, file paths, status codes, and the primary "Crawl Fact" labels. 

**Application Rules:**
- Use `mono-label` for all metadata caps and status chips.
- Use `mono-code` for all data values extracted from HTML or system logs.
- AI-generated text in the CLI should be rendered in `Violet-Purple` with the `mono-code` role.

## Layout & Spacing

The system follows a strict **4px grid** to accommodate high-density data views.

### Layout Model
- **Grid:** A 12-column fluid grid for standard dashboard views. 
- **The CLI Side-Panel:** A fixed 400px wide panel on the right or left for persistent command-line interaction and log streaming.
- **Density:** Default to "High Density" (4px/8px internal padding) for data tables and diff viewers. Use "Standard" (16px) for settings and high-level reports.

### Responsive Behavior
- **Desktop:** 3-column layout (Navigation / Main Content / CLI Panel).
- **Tablet:** CLI Panel becomes a collapsible overlay.
- **Mobile:** Single column focus. Typography scales down slightly; `headline-lg` becomes `18px` on mobile devices.

## Elevation & Depth

Elevation is achieved through **Tonal Layers** rather than shadows. In a "Quiet Authority" system, shadows are perceived as visual noise.

- **Base Layer (#1A1A1A):** The foundation for the CLI and global background.
- **Surface Layer (#262626):** Main content containers and cards.
- **Raised Layer (#343A40):** Active states, hover targets, and tooltips.
- **AI Special Depth:** AI Interpretation cards use a subtle **Backdrop Blur** (12px) combined with a low-opacity Violet-Purple mesh gradient background to signify their "synthetic" nature, distinguishing them from the solid-fill "Fact" cards.

## Shapes

The shape language is "Soft" (0.25rem/4px) to maintain a crisp, professional edge that feels technical but not aggressive.

- **Base Radius:** 4px for buttons, input fields, and status chips.
- **Container Radius:** 8px (rounded-lg) for main content cards and modals.
- **Pill Shape:** Reserved exclusively for active "Crawl Status" indicators to distinguish them from static data chips.

## Components

### Command Palette (Cmd+K)
The central nervous system of the platform. A centered modal with a search input. Use `mono-code` for command suggestions and `text-dim` for descriptions. Results are categorized by "Command," "Fact Search," and "AI Insight."

### Crawl Status Chip
A pill-shaped indicator. When active, it features a 2px pulsing dot (Emerald for success, Blue for active). The pulse should be a slow, rhythmic opacity fade (1.5s duration) to maintain "Quiet Authority."

### AI Interpretation vs. Crawl Fact Cards
- **Fact Cards:** Solid 1px border (#343A40), `Indigo-Blue` header strip, `mono-code` text.
- **AI Cards:** 1px border (#8B5CF6), subtle violet mesh gradient background, "Sparkle" icon in the top right.

### Provenance Block
A small footer element at the bottom of AI Interpretation cards. Always starts with "Source:" followed by a `mono-label` link to the specific Crawl Fact or code snippet that generated the insight.

### Diff Panel
A side-by-side or unified text viewer using `IBM Plex Mono`. 
- **Additions:** Subtle green background (#10B981 at 15% opacity) with a `+` gutter marker.
- **Deletions:** Subtle rose background (#E11D48 at 15% opacity) with a `-` gutter marker.

### Buttons & Inputs
- **Primary:** Solid `Indigo-Blue` with white text.
- **Ghost:** `border-subtle` with `text-dim`.
- **Inputs:** Dark background (#1A1A1A) with 1px border. Focus state uses a 1px `Indigo-Blue` glow.