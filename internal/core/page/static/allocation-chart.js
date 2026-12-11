// allocation-chart.js draws the bars of the allocation on the dashboard: for
// each view, one horizontal bar of 100%, cut into one segment for each item
// in the order of the table, each segment as wide as the share of its item.
// For each chart area [id^="allocation-"][id$="-chart"], it reads the items
// from the JSON in the element with the same id that ends in -data, and
// replaces the text in the area with the bar. The bar takes the width of its
// area, and draws again when that width changes. It draws the shares as the
// JSON gives them and computes no share. The square at the start of each row
// of the table has the color of the segment, so the table is the legend.
(function () {
  "use strict";

  if (typeof Plot === "undefined") {
    return;
  }

  // Each item names the CSS variable of @theme of its color, the same
  // variable as the square of its row. A variable without a value is gray.
  var style = getComputedStyle(document.documentElement);
  function colorOf(variable) {
    return style.getPropertyValue(variable).trim() || "gray";
  }
  // The share in a segment has the color of the card.
  var textColor = style.getPropertyValue("--color-surface").trim() || "white";

  // textWidth returns the width in px of text in the 10 px system-ui font of
  // Plot. A hidden span in area measures the text with the rules of the page.
  function textWidth(area, text) {
    var probe = document.createElement("span");
    probe.style.cssText = "position:absolute;visibility:hidden;white-space:nowrap;font:10px system-ui,sans-serif";
    probe.textContent = text;
    area.appendChild(probe);
    var width = probe.getBoundingClientRect().width;
    probe.remove();
    return width;
  }

  function chartOf(area) {
    var source = document.getElementById(area.id.replace(/-chart$/, "-data"));
    if (!source) {
      return null;
    }
    var items = (JSON.parse(source.textContent) || []).map(function (it) {
      return {
        label: it.code ? it.name + "（" + it.code + "）" : it.name,
        share: it.share,
        text: it.share.toFixed(1) + "%",
        color: colorOf(it.color)
      };
    });
    if (items.length === 0) {
      return null;
    }
    // The bar ends at the sum of the shares as the table shows them, so it
    // takes the full width also when the rounded shares add up to 99.9.
    var end = items.reduce(function (sum, it) {
      return sum + it.share;
    }, 0);
    var drawnWidth = 0;

    return function draw() {
      var width = Math.floor(area.clientWidth);
      if (width === 0 || width === drawnWidth || end <= 0) {
        return;
      }
      drawnWidth = width;
      // A segment shows its share only when the text fits in it.
      items.forEach(function (it) {
        it.shown = (it.share / end) * width >= textWidth(area, it.text) + 8 ? it.text : "";
      });
      var chart = Plot.plot({
        width: width,
        height: 36,
        margin: 0,
        x: { axis: null, domain: [0, end] },
        y: { axis: null },
        color: { type: "identity" },
        marks: [
          // The insets leave a thin line of the white card between segments.
          Plot.barX(items, Plot.stackX({ x: "share", fill: "color", order: null, insetLeft: 0.5, insetRight: 0.5, title: function (it) { return it.label + " " + it.text; } })),
          Plot.text(items, Plot.stackX({ x: "share", order: null, text: "shown", fill: textColor }))
        ]
      });
      area.replaceChildren(chart);
    };
  }

  var draws = [];
  document.querySelectorAll('[id^="allocation-"][id$="-chart"]').forEach(function (area) {
    var draw = chartOf(area);
    if (draw) {
      draws.push(draw);
    }
  });
  function drawAll() {
    draws.forEach(function (draw) {
      draw();
    });
  }
  drawAll();
  window.addEventListener("resize", drawAll);
})();
