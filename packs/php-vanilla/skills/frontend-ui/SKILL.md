---
name: frontend-ui
description: Use when building, styling, fixing, or reviewing server-rendered HTML views, layered CSS tokens, progressive ES modules, or UI copy.
---

# Frontend & UI Craft Playbook (HTML + Layered CSS + ES Modules)

Load when touching `ui/`, `public/assets/`, copy registries, or design tokens.

## 1. Identity & Surface Modes (`UI Art Director`)
- **`Persuade` surfaces:** Expressive `<picture>` art (`AVIF`/`WebP`, explicit `width`/`height`, `fetchpriority="high"`), crisp display typography, `01 / EYEBROW` labels, clear primary CTA, charcoal/stone surfaces with `1px` hairlines.
- **`Operate` surfaces:** Scannable ruled tables (`tabular-nums`), accessible semantic statuses (never color alone), one `<h1>` and one primary action per view.
- **Bans:** No purple/neon gradients, fake glassmorphism, blob glows, sparkle/brain icons, or LLM copy clichés (`unleash`, `supercharge`, `seamless`, `elevate`, `robust`). Write direct `actor + verb + object` prose and 3-part errors (what/why/fix).

## 2. Token & CSS Discipline (Zero Build Step)
- Define raw colors, spacing, type, radii, shadows, z-index, and durations only in `public/assets/css/tokens.css` under `@layer tokens`; consume `var(--*)` everywhere else (no raw hex/rgb/px/rem outside media/container breakpoints, `0`, `100%`, `fr`).
- Wrap every stylesheet rule inside `@layer tokens, reset, base, layout, components, utilities;` with zero `!important` and zero `#id` selectors.
- Scope components under `.c-<name>`, let `.l-*` primitives own spacing, and prefer logical CSS properties and native `<dialog>`/`<details>`/`popover`.

## 3. Templates, Strict CSP & Accessibility
- **Zero-JS baseline:** All navigation, `GET` filters, and `POST` flows (`303 See Other` or `422` re-render) work with JS disabled.
- **Templates (`ui/`):** Begin with `<?php declare(strict_types=1); ?>` and escape dynamically via `<?= e(...) ?>`, `url()`, `asset()`, `component()`, `slot()`, `asset_tags()`—never raw `echo`/`print`/`printf`.
- **CSP (`script-src 'self'; style-src 'self'`):** Zero inline `<script>`/`<style>`, `style=""`, `on*=""`, `javascript:`, JS `el.style`, `innerHTML`, `eval`, or Node/npm tools. Clone `<template>` nodes and set `textContent`.
- **Accessibility:** Verify `1440x900`, `390x844`, and `320px` reflow; WCAG 2.2 AA contrast (`4.5:1` text, `3:1` controls); `<label for>`; visible `:focus-visible`; `prefers-reduced-motion`.
