// app.js: the web UI's one script (D40, docs/WEB-UI-DESIGN.md "Help and the script").
// It only adds to a page that already works without it:
//   - Ctrl K or ⌘ K opens a palette that submits to /ui/search, as the search page's form does;
//   - ? opens the page's help <details> as a drawer, and Esc closes it;
//   - Esc hides a product-word tooltip, and a tooltip near the right edge opens leftwards.
// It never fetches, never writes storage, never writes markup from text, and never sends a
// request a form could not send.
"use strict";
(function () {
  if (!document.body || !document.body.classList.contains("shell")) {
    return; // the sign-in gate and the bare pages carry no palette or help
  }

  var typing = function (el) {
    if (!el) return false;
    var tag = el.tagName;
    return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || el.isContentEditable;
  };

  // ---- the palette: a dialog holding a GET form to /ui/search ----
  var palette = null;
  var buildPalette = function () {
    var dialog = document.createElement("dialog");
    dialog.className = "palette";
    dialog.setAttribute("aria-label", "Search Cairnbook");
    var form = document.createElement("form");
    form.method = "get";
    form.action = "/ui/search";
    form.setAttribute("role", "search");
    var label = document.createElement("label");
    label.className = "visually-hidden";
    label.htmlFor = "palette-q";
    label.textContent = "Search Cairnbook";
    var input = document.createElement("input");
    input.type = "search";
    input.name = "q";
    input.id = "palette-q";
    input.autocomplete = "off";
    input.placeholder = "Search tasks, learnings, directives…";
    var hint = document.createElement("p");
    hint.className = "palette-hint";
    hint.textContent = "Enter to search · Esc to close";
    form.append(label, input, hint);
    dialog.append(form);
    dialog.addEventListener("click", function (e) {
      if (e.target === dialog) dialog.close(); // a click on the backdrop
    });
    document.body.append(dialog);
    return dialog;
  };
  var openPalette = function () {
    if (typeof HTMLDialogElement === "undefined") {
      window.location.assign("/ui/search"); // no dialog: the search page is the same thing
      return;
    }
    palette = palette || buildPalette();
    if (!palette.open) palette.showModal();
    var q = palette.querySelector("input");
    q.value = "";
    q.focus();
  };

  // ---- the help drawer: the page's own <details>, shown at the side ----
  var help = document.getElementById("help");
  var opener = null;
  var openHelp = function () {
    if (!help) return;
    opener = document.activeElement;
    help.classList.add("drawer");
    help.open = true;
    help.querySelector("summary").focus();
  };
  var closeHelp = function () {
    if (!help || !help.classList.contains("drawer")) return false;
    help.classList.remove("drawer");
    help.open = false;
    if (opener && opener.focus) opener.focus();
    return true;
  };
  if (help) {
    help.addEventListener("toggle", function () {
      if (!help.open) help.classList.remove("drawer");
    });
  }

  // ---- product-word tooltips: Esc hides one, and one near the edge opens leftwards ----
  var place = function (term) {
    var tip = term.querySelector(".tip");
    if (!tip) return;
    term.classList.remove("tip-left", "tip-hidden");
    var r = tip.getBoundingClientRect();
    if (r.right > document.documentElement.clientWidth - 8) term.classList.add("tip-left");
  };
  document.querySelectorAll(".term").forEach(function (term) {
    term.addEventListener("mouseenter", function () { place(term); });
    term.addEventListener("focus", function () { place(term); });
    term.addEventListener("blur", function () { term.classList.remove("tip-hidden"); });
  });

  // ---- the ratify form's length meter (#306): the six text fields, in characters ----
  var meter = document.querySelector("form.ratify .meter-line");
  if (meter) {
    var form = meter.closest("form");
    var budget = parseInt(meter.getAttribute("data-budget"), 10) || 0;
    var names = ["title", "applies_when", "rule", "rationale", "reviewer_check", "example"];
    var count = function () {
      var n = 0;
      names.forEach(function (name) {
        var el = form.elements[name];
        if (el) n += Array.from(el.value).length;
      });
      meter.querySelector(".meter-n").textContent = String(n);
      var bar = meter.querySelector("meter");
      if (bar) bar.value = n;
      meter.classList.toggle("over", budget > 0 && n > budget);
    };
    form.addEventListener("input", count);
  }

  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && (e.key === "k" || e.key === "K")) {
      e.preventDefault();
      openPalette();
      return;
    }
    if (e.key === "Escape") {
      var t = document.activeElement;
      if (t && t.classList && t.classList.contains("term")) {
        t.classList.add("tip-hidden");
        return;
      }
      if (closeHelp()) e.preventDefault();
      return;
    }
    // a, r, d choose accepted, rejected or deferred in the decide form of the focused card, or
    // the first one, and move to its note (#305). Nothing is sent: the operator still submits.
    var pick = { a: "accepted", r: "rejected", d: "deferred" }[e.key];
    if (pick && !e.ctrlKey && !e.metaKey && !e.altKey && !typing(document.activeElement)) {
      var card = document.activeElement && document.activeElement.closest && document.activeElement.closest("article");
      var form = (card && card.querySelector("form.decide")) || document.querySelector("form.decide");
      var sel = form && form.querySelector('select[name="status"]');
      if (sel) {
        e.preventDefault();
        sel.value = pick;
        var note = form.querySelector('textarea[name="note"]');
        if (note) note.focus();
      }
      return;
    }
    if (e.key === "?" && !e.ctrlKey && !e.metaKey && !e.altKey && !typing(document.activeElement)) {
      e.preventDefault();
      if (help && help.classList.contains("drawer")) closeHelp();
      else openHelp();
    }
  });
})();
