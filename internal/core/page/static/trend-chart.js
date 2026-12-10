// trend-chart.js draws the chart of the trend on the dashboard: a stacked
// area of the value of each asset kind on each day, so that the top edge is
// the total. It reads the rows from the JSON in #trend-data and replaces the
// text in #trend-chart with the chart. The chart takes the width of
// #trend-chart, and draws again when that width changes. It reads the color
// of each asset kind from #kind-colors.
(function () {
  "use strict";

  var source = document.getElementById("trend-data");
  var area = document.getElementById("trend-chart");
  if (!source || !area || typeof Plot === "undefined") {
    return;
  }

  // Each value is an integer of yen, which JavaScript holds exactly below
  // 2^53. A date YYYY-MM-DD is midnight in UTC, as in the UTC scale of Plot.
  var rows = JSON.parse(source.textContent).map(function (row) {
    return { date: new Date(row.date + "T00:00:00Z"), kind: row.kind, value: row.value };
  });

  // The legend shows only the asset kinds with a value on some day, in the
  // order of the rows.
  var kinds = [];
  rows.forEach(function (row) {
    if (row.value !== 0 && kinds.indexOf(row.kind) === -1) {
      kinds.push(row.kind);
    }
  });
  rows = rows.filter(function (row) {
    return kinds.indexOf(row.kind) !== -1;
  });

  // An area needs two days, and a legend needs a kind with a value. Without
  // them, a short text replaces the text that the chart needs JavaScript.
  var days = {};
  rows.forEach(function (row) {
    days[row.date.getTime()] = true;
  });
  if (kinds.length === 0) {
    area.textContent = "この期間に、評価額が0円より大きい日がありません。";
    return;
  }
  if (Object.keys(days).length < 2) {
    area.textContent = "推移の図は、2日以上の記録があると出ます。";
    return;
  }

  // Each asset kind has the color of the CSS variable of @theme that
  // #kind-colors names for it, the same color as in the allocation by asset
  // kind. Without a color for each kind, Plot chooses the colors.
  var style = getComputedStyle(document.documentElement);
  var kindColor = {};
  var colors = document.getElementById("kind-colors");
  if (colors) {
    JSON.parse(colors.textContent).forEach(function (c) {
      kindColor[c.kind] = style.getPropertyValue(c.variable).trim();
    });
  }
  var color = { legend: true, domain: kinds };
  var range = kinds.map(function (kind) {
    return kindColor[kind];
  });
  if (range.every(Boolean)) {
    color.range = range;
  }

  var drawnWidth = 0;

  function draw() {
    var width = Math.floor(area.clientWidth);
    if (width === 0 || width === drawnWidth) {
      return;
    }
    drawnWidth = width;
    var chart = Plot.plot({
      width: width,
      height: 300,
      marginLeft: 80,
      x: { type: "utc", label: null },
      y: { grid: true, label: "評価額（円）" },
      color: color,
      marks: [
        Plot.areaY(rows, { x: "date", y: "value", fill: "kind", tip: true }),
        Plot.ruleY([0])
      ]
    });
    area.replaceChildren(chart);
  }

  draw();
  window.addEventListener("resize", draw);
})();
