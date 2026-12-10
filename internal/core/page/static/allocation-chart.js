// allocation-chart.js draws the bar charts of the allocation on the dashboard:
// one horizontal bar for the share of each item of a view. For each chart
// area [id^="allocation-"][id$="-chart"], it reads the items from the JSON in
// the element with the same id that ends in -data, and replaces the text in
// the area with the chart. The chart takes the width of its area, and draws
// again when that width changes. It draws the shares as the JSON gives them
// and computes no share.
(function () {
  "use strict";

  if (typeof Plot === "undefined") {
    return;
  }

  // The view by asset kind draws each kind in its color: the CSS variable of
  // @theme that #kind-colors names for the kind. A kind without a color is
  // gray, as in trend-chart.js. The other views draw every bar in the accent
  // color.
  var style = getComputedStyle(document.documentElement);
  var accent = style.getPropertyValue("--color-accent").trim() || "currentColor";
  var noKindColor = "gray";
  var kindColor = {};
  var colors = document.getElementById("kind-colors");
  if (colors) {
    JSON.parse(colors.textContent).forEach(function (c) {
      kindColor[c.kind] = style.getPropertyValue(c.variable).trim();
    });
  }

  // shorten returns the label, cut with an ellipsis at the end so that it
  // fits in width px in the 10 px system-ui font of Plot. A hidden span in
  // area measures the text with the rules of the page, such as the space
  // between Japanese and Latin text, so every label uses the full width.
  function shorten(area, label, width) {
    var probe = document.createElement("span");
    probe.style.cssText = "position:absolute;visibility:hidden;white-space:nowrap;font:10px system-ui,sans-serif";
    area.appendChild(probe);
    function fits(text) {
      probe.textContent = text;
      return probe.getBoundingClientRect().width <= width;
    }
    var shown = label;
    if (!fits(label)) {
      var chars = Array.from(label);
      while (chars.length > 0 && !fits(chars.join("") + "…")) {
        chars.pop();
      }
      shown = chars.join("") + "…";
    }
    probe.remove();
    return shown;
  }

  function chartOf(area) {
    var source = document.getElementById(area.id.replace(/-chart$/, "-data"));
    if (!source) {
      return null;
    }
    var byKind = area.getAttribute("data-by-kind") === "true";
    var items = (JSON.parse(source.textContent) || []).map(function (it) {
      return {
        label: it.code ? it.name + "（" + it.code + "）" : it.name,
        share: it.share,
        color: byKind ? kindColor[it.name] || noKindColor : accent
      };
    });
    if (items.length === 0) {
      return null;
    }
    var drawnWidth = 0;

    return function draw() {
      var width = Math.floor(area.clientWidth);
      if (width === 0 || width === drawnWidth) {
        return;
      }
      drawnWidth = width;
      // The labels take at most two fifths of the width, and a longer label
      // ends with an ellipsis. The table shows the full label.
      var marginLeft = Math.min(Math.round(width * 0.4), 160);
      var labelWidth = marginLeft - 8;
      var chart = Plot.plot({
        width: width,
        height: items.length * 28 + 8,
        marginLeft: marginLeft,
        marginRight: 48,
        x: { axis: null, domain: [0, 100] },
        y: { domain: items.map(function (it) { return it.label; }), label: null },
        color: { type: "identity" },
        marks: [
          Plot.barX(items, { x: "share", y: "label", fill: "color" }),
          Plot.text(items, {
            x: "share",
            y: "label",
            text: function (it) { return it.share.toFixed(1) + "%"; },
            textAnchor: "start",
            dx: 4
          }),
          Plot.axisY({
            tickSize: 0,
            tickFormat: function (label) { return shorten(area, label, labelWidth); }
          })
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
