---
name: frontend-ui
description: Craft classy Dark-First Classical Fine-Art and Modern Architectural interfaces using server-rendered PHP HTML, layered CSS tokens, progressive-enhancement ES modules, and direct human copy.
---

# Frontend & UI Craft Playbook (Vanilla HTML + Layered CSS + ES Modules)

Load this skill when touching `ui/`, `public/assets/`, copy registries, or visual design tokens.

---

## 1. Visual Identity & Surface Modes (`UI Art Director` Mindset)

Build a calm, high-contrast, dark-first identity pairing **Classical Fine-Art depth** with **Warm Architectural precision**—avoiding generic template layouts and SaaS cliché styling.

- **`Persuade` Surfaces (Landing, Overview, Onboarding):**
  - Compose expressive `<picture>` artwork (`AVIF` + `WebP`, explicit `width`/`height`, `fetchpriority="high"` on hero), tight-tracked display typography, numbered architectural eyebrows (`01 / OVERVIEW`), clear primary CTAs, and layered charcoal/stone surfaces with `1px` architectural hairlines.
- **`Operate` Surfaces (Dashboards, Tables, Admin):**
  - Prioritize speed and scannability: ruled data tables with `font-variant-numeric: tabular-nums`, clear semantic status indicators (never color alone), one `<h1>`, and one clear primary action per view.
- **Hard Anti-Slop Bans:**
  - **Visuals:** Never use generic purple/indigo/neon-cyan gradients, blurry glow blobs, ubiquitous fake glassmorphism, stock tech cartoons, or sparkle/brain/magic-wand icons.
  - **Copy:** Never write LLM hype filler (`unleash`, `supercharge`, `seamless`, `elevate`, `delve`, `leverage`, `robust`, `magic`). Use direct `actor + active verb + concrete object` sentences and actionable 3-part errors (what failed, why, how to fix).

---

## 2. Token & CSS Architecture (Zero Build Step)

- **Living Single Source of Truth (`public/assets/css/tokens.css`):**
  - Every raw color, spacing step, font size, radius, shadow, z-index, and motion duration belongs in `tokens.css` inside `@layer tokens`.
  - Outside `tokens.css`, consume semantic custom properties (`var(--color-*)`, `var(--space-*)`, etc.)—never raw hex/rgb/oklch colors or raw `px`/`rem`/`em`/`ms`/`s` values (except configured `rem` breakpoints inside `@media`/`@container` preludes, `0`, `100%`, and grid `fr`).
- **Cascade Order:** `@layer tokens, reset, base, layout, components, utilities;`. Every rule in every CSS file sits inside an `@layer` block—never write unlayered CSS.
- **Clean Selectors & Rules:**
  - Never use `!important` anywhere (including `tokens.css`).
  - Never use `#id` selectors in CSS.
  - Scope component styles under `.c-<name>` (`.c-<name>__<part>`, `.c-<name>--<variant>`); let parent layout primitives (`.l-stack`, `.l-cluster`, `.l-grid`, `.l-split`, `.l-center`, `.l-band`) own outer spacing.
  - Prefer logical properties (`margin-inline`, `padding-block`, `inline-size`, `block-size`) and native HTML primitives (`<dialog>`, `<details>`, `popover`).

---

## 3. Server-Rendered Templates & Strict CSP

- **Zero-JS Baseline:** Every navigation flow, filter (`GET`), state mutation (`POST` -> `303 See Other` redirect or `422` validation re-render with focusable error summary), and destructive confirmation route works completely with JavaScript disabled.
- **Strict Output Escaping:**
  - Start every template in `ui/` with `<?php declare(strict_types=1); ?>`.
  - Emit dynamic values exclusively through `<?= e(...) ?>`, `<?= url(...) ?>`, `<?= asset(...) ?>`, `<?= component(...) ?>`, `<?= slot(...) ?>`, and `<?= asset_tags() ?>`. Never write unescaped `<?= $var ?>`, `echo`, `print`, or `printf` in templates.
  - Render third-party or user-submitted text strictly as escaped plain text with explicit provenance and `dir="auto"`.
- **Zero Inline Scripts, Styles, or Unsafe JS Sinks (`script-src 'self'; style-src 'self'`):**
  - Never emit `<script>` without `src=`, `<style>`, `style=""` attributes, `on*=""` event attributes, `javascript:` URLs, or JS `.style` property mutations (`el.style.x`, `el.style['x']`).
  - Write vanilla ES modules (`public/assets/js/app.js` + `js/components/<name>.js`) with zero build tools and zero Node/npm artifacts (`package.json`, `node_modules/`, Vite/Webpack/Tailwind configs are banned).
  - Build dynamic DOM nodes by cloning server-rendered `<template>` elements and setting `textContent`—never `innerHTML`, `outerHTML`, `insertAdjacentHTML`, `document.write`, `eval()`, or `new Function()`.

---

## 4. Accessibility & Verification Checklist

1. Verify desktop (`1440x900`) and mobile (`390x844`) layouts, single-column reflow down to `320px`, and WCAG 2.2 AA contrast (>= 4.5:1 text, >= 3:1 control borders).
2. Ensure every control has a `<label for>`, keyboard `Tab` focus rings stay visible (`:focus-visible`), and animations respect `prefers-reduced-motion`.
