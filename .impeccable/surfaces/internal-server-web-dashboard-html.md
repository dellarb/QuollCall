---
version: 1
slug: "internal-server-web-dashboard-html"
primary_target: "internal/server/web/dashboard.html"
related_targets: ["internal/server/web/operations.html","internal/server/web/style.css"]
---

Scope: the whole private admin UI (internal/server/web). Mode: Operate. Audience: a solo self-hosting operator, weekly desktop check-ins plus feedback triage. Constraints: server-rendered html/template, no JS, inline SVG charts, strict CSP (self only), every route/form kept.

## Direction contract

THESIS: Each product reads like a station timetable. Columns are fixed, times and numbers align, and one yellow band marks what needs attention. This replaces the category default of rounded KPI cards on a grey dashboard.

OWN-WORLD: White sheet, ink #121417, timetable yellow #F2C500 reserved for the shell band and needs-you marks, route blue #1F4EA8 for data and links, signal red only for errors and danger. One self-hosted grotesk (Archivo) with tabular figures. 1px ruled rows, a 3px ink rule under headers, square corners, no shadows, no cards.

STORY: The operator lands and sees two things at once: whether the product is healthy and growing, and whether anything needs them. From there they drill into feedback or installations in one click, and leave.

FIRST VIEWPORT: A yellow band holds the wordmark, the system nav and the product tabs. Below it, the product name with a one-line filter summary. A ruled stat row comes next. Then the reporting trend fills two thirds of the width, with a "Needs you" list in the other third. Version adoption follows as a route line with stations. The signature move is that route line.

FORM: Station Timetable, position 4 on the ordered list; seed:6e24a81c4f3bda15. Raises: columns never move, rows newest first (split-flap); yellow is reserved (orienteering); dense tables with no wrappers (doujin); revoked, archived and blocked items cancel in place with a stamp (ticket wallet).

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance
