#!/usr/bin/env python3
"""Writes docs/demo.svg: an animated terminal showing golaunch init + exec.

Run from the repo root:  python3 scripts/make-demo-svg.py
Edit SESSION below to change what the demo shows. The SVG uses only CSS animations,
so it plays on GitHub (and follows the viewer's light/dark theme).
"""
from html import escape
from pathlib import Path

# Each entry: (kind, parts, pause_after_seconds)
#   kind "cmd"  -> typed after a "$" prompt; parts are (style, text)
#   kind "out"  -> appears at once
SESSION = [
    ("cmd", [("bin", "golaunch"), ("arg", " init")], 0.5),
    ("out", [("ok", "✔"), ("dim", " Wrote .golaunch.yml for a node project (found package.json)")], 0.9),
    ("cmd", [("bin", "golaunch"), ("arg", " exec"), ("flag", " --secret"), ("arg", " NPM_TOKEN")], 0.5),
    ("out", [("run", "▶"), ("txt", " services")], 0.3),
    ("out", [("pipe", "│"), ("dim", " Starting postgres (postgres:18)")], 0.5),
    ("out", [("run", "▶"), ("txt", " install"), ("dim", " (node:24)")], 0.3),
    ("out", [("pipe", "│"), ("cmdl", " + npm ci")], 1.0),
    ("out", [("ok", "✔"), ("txt", " install"), ("dim", " 8.1s")], 0.3),
    ("out", [("run", "▶"), ("txt", " test"), ("dim", " (node:24)")], 0.3),
    ("out", [("pipe", "│"), ("cmdl", " + npm test")], 0.8),
    ("out", [("pipe", "│"), ("dim", " 42 passing · token="), ("mask", "********")], 0.4),
    ("out", [("ok", "✔"), ("txt", " test"), ("dim", " 3.2s")], 0.3),
    ("out", [("skip", "–"), ("dim", " publish skipped (only on main)")], 0.5),
    ("out", [("pass", "Build passed"), ("dim", " in 12.4s")], 3.5),
]

W, LINE_H, TOP, LEFT = 760, 24, 66, 22
CHAR_W = 7.85          # width of one character at 13px monospace
TYPE_S = 0.055         # seconds per typed character
FADE_S = 0.3

H = TOP + LINE_H * (len(SESSION) - 1) + 30

# Work out when each line appears.
t, starts, type_ends = 0.4, [], []
for kind, parts, pause in SESSION:
    starts.append(t)
    if kind == "cmd":
        chars = sum(len(text) for _, text in parts)
        t += chars * TYPE_S
    type_ends.append(t)
    t += pause
TOTAL = t + FADE_S


def pct(x):
    return f"{100 * x / TOTAL:.3f}%"


css, body = [], []
hide_at, gone_at = TOTAL - FADE_S, TOTAL
for i, (kind, parts, _) in enumerate(SESSION):
    s = starts[i]
    css.append(f"""
    @keyframes show-{i} {{ 0%, {pct(s)} {{ opacity: 0; }} {pct(s + 0.01)}, {pct(hide_at)} {{ opacity: 1; }} {pct(gone_at - 0.01)}, 100% {{ opacity: 0; }} }}
    .g{i} {{ animation: show-{i} {TOTAL:.2f}s linear infinite both; }}""")
    y = TOP + i * LINE_H
    spans = "".join(f'<tspan class="{st}">{escape(tx)}</tspan>' for st, tx in parts)
    if kind == "cmd":
        chars = sum(len(tx) for _, tx in parts)
        width = chars * CHAR_W + 6
        css.append(f"""
    @keyframes type-{i} {{ 0%, {pct(s)} {{ transform: scaleX(1); }} {pct(type_ends[i])}, 100% {{ transform: scaleX(0); }} }}
    .c{i} {{ transform-box: fill-box; transform-origin: 100% 50%; animation: type-{i} {TOTAL:.2f}s steps({chars}, end) infinite both; }}""")
        body.append(f"""  <g class="g{i}">
    <text x="{LEFT}" y="{y}" class="t prompt">$</text>
    <text x="{LEFT + 16}" y="{y}" class="t" xml:space="preserve">{spans}</text>
    <rect class="cover c{i}" x="{LEFT + 15}" y="{y - 14}" width="{width:.0f}" height="19" />
  </g>""")
    else:
        body.append(f"""  <g class="g{i}">
    <text x="{LEFT}" y="{y}" class="t" xml:space="preserve">{spans}</text>
  </g>""")

svg = f"""<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" aria-label="golaunch terminal demo: golaunch init writes a pipeline for a Node project, then golaunch exec runs it in Docker with a Postgres service, masks a secret, skips a main-only step and reports Build passed">
  <title>golaunch terminal session</title>
  <style>
    :root {{ --bg: #ffffff; --bar: #f8fafc; --line: #e2e8f0; --dots: #cbd5e1; --title: #64748b;
            --text: #1e293b; --dim: #64748b; --bin: #4338ca; --prompt: #4f46e5; --flag: #7c3aed;
            --ok: #059669; --run: #d97706; --skip: #94a3b8; --cmdl: #2563eb; --mask: #b45309; }}
    @media (prefers-color-scheme: dark) {{
      :root {{ --bg: #0d1117; --bar: #161b22; --line: #30363d; --dots: #484f58; --title: #8b949e;
              --text: #e6edf3; --dim: #8b949e; --bin: #a5b4fc; --prompt: #818cf8; --flag: #c4b5fd;
              --ok: #3fb950; --run: #f0b429; --skip: #6e7681; --cmdl: #79c0ff; --mask: #f0b429; }}
    }}
    .t {{ font-family: 'JetBrains Mono', ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, 'Liberation Mono', monospace; font-size: 13px; fill: var(--text); }}
    .title {{ font-family: Inter, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; font-size: 12px; font-weight: 500; fill: var(--title); }}
    .bg {{ fill: var(--bg); }} .bar {{ fill: var(--bar); }} .sep {{ stroke: var(--line); }} .dot {{ fill: var(--dots); }}
    .frame {{ fill: none; stroke: var(--line); }}
    .cover {{ fill: var(--bg); }}
    .prompt {{ fill: var(--prompt); font-weight: 600; }}
    .bin {{ fill: var(--bin); font-weight: 600; }} .arg {{ fill: var(--text); }} .flag {{ fill: var(--flag); }}
    .dim {{ fill: var(--dim); }} .txt {{ fill: var(--text); }} .ok {{ fill: var(--ok); font-weight: 600; }}
    .run {{ fill: var(--run); font-weight: 600; }} .skip {{ fill: var(--skip); }}
    .cmdl {{ fill: var(--cmdl); }} .mask {{ fill: var(--mask); }} .pass {{ fill: var(--ok); font-weight: 700; }}
    .pipe {{ fill: var(--skip); }}
    @media (prefers-reduced-motion: reduce) {{ [class^="g"], .cover {{ animation: none !important; opacity: 1; transform: scaleX(0); }} }}
{''.join(css)}
  </style>
  <defs>
    <clipPath id="window"><rect x="0.5" y="0.5" width="{W - 1}" height="{H - 1}" rx="12" ry="12" /></clipPath>
  </defs>
  <g clip-path="url(#window)">
    <rect class="bg" x="0" y="0" width="{W}" height="{H}" />
    <rect class="bar" x="0" y="0" width="{W}" height="38" />
    <line class="sep" x1="0" y1="38" x2="{W}" y2="38" stroke-width="1" />
    <circle class="dot" cx="20" cy="19" r="4.5" />
    <circle class="dot" cx="35" cy="19" r="4.5" />
    <circle class="dot" cx="50" cy="19" r="4.5" />
    <text x="{W / 2:.0f}" y="23" text-anchor="middle" class="title">golaunch — zsh</text>
{chr(10).join(body)}
  </g>
  <rect class="frame" x="0.5" y="0.5" width="{W - 1}" height="{H - 1}" rx="12" ry="12" stroke-width="1" />
</svg>
"""

out = Path(__file__).resolve().parent.parent / "docs" / "demo.svg"
out.write_text(svg)
print(f"wrote {out} ({len(svg)} bytes, {TOTAL:.1f}s loop)")
