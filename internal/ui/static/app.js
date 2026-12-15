// app.js: the web UI's one script (D40, docs/WEB-UI-DESIGN.md "Help and the script").
// It only adds to a page that already works without it:
//   - Ctrl K or ⌘ K opens a palette that submits to /ui/search, as the search page's form does;
//   - ? opens the page's help <details> as a drawer, and Esc closes it;
//   - Esc hides a product-word tooltip, and a tooltip near the right edge opens leftwards;
//   - a decision link (Accept, Reject, Defer, Supersede) opens the page's one decision dialog
//     instead of going to the learning's page (#321). The dialog's form is a plain POST;
//   - a directive's code or title on the directives list opens that directive's detail, which the
//     page already holds in a <template>, in one dialog instead of going to its page (#322);
//   - the task page's five sections become tabs, picked by the URL hash (#323);
//   - the dashboard, tasks list and task page reload on the interval the settings page chose, which
//     the server draws as data-refresh; a reload waits while the user is typing (#324).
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

  // ---- the decision dialog (#321): the page's <dialog id="decide-dialog">, opened by a decision link ----
  // Everything it needs is in the clicked link's data- attributes: data-decide (the status to start
  // on), data-id, data-action (where the form posts), data-from (the return target, or "learning"),
  // data-current (the learning's status now), data-sources (directive codes, space apart),
  // data-note and data-superseded-by (an agent's suggestion, when it is this decision). The csrf
  // value is already in the dialog's form. Without HTMLDialogElement the link is left to navigate.
  var decision = document.getElementById("decide-dialog");
  var canDecide = !!decision && typeof HTMLDialogElement !== "undefined" && typeof decision.showModal === "function";
  var decisionOpener = null;
  var decisionProposed = true;
  // The words of the "source-warning" block of layout.html, around the directive's code.
  var sourceBefore = "This learning is a source of directive ";
  var sourceAfter = ". Changing its decision does not change the directive.";

  /**
   * Shows or hides the dialog's dependent fields for the chosen status. A hidden field is also
   * disabled, so it is not sent. Defer is a choice only while the learning is proposed.
   */
  var syncDecision = function () {
    var form = decision.querySelector("form");
    var status = form.elements["status"].value;
    [["superseded", "superseded_by"], ["deferred", "until"]].forEach(function (pair) {
      var field = decision.querySelector('[data-for="' + pair[0] + '"]');
      var on = status === pair[0];
      field.hidden = !on;
      form.elements[pair[1]].disabled = !on;
    });
    decision.querySelector('[data-field="redecision"]').hidden = decisionProposed;
    var defer = form.elements["status"].querySelector('option[value="deferred"]');
    defer.disabled = defer.hidden = !decisionProposed;
  };

  /**
   * Fills the dialog from a decision link and opens it modally. Text from the link is only ever set
   * as text, never as markup.
   */
  var openDecision = function (link) {
    if (decision.open) return;
    var form = decision.querySelector("form");
    decisionOpener = link;
    decisionProposed = link.getAttribute("data-current") === "proposed";
    form.action = link.getAttribute("data-action") || "";
    form.elements["from"].value = link.getAttribute("data-from") || "";
    form.elements["status"].value = link.getAttribute("data-decide") || "";
    form.elements["superseded_by"].value = link.getAttribute("data-superseded-by") || "";
    form.elements["until"].value = form.elements["until"].defaultValue;
    form.elements["note"].value = link.getAttribute("data-note") || "";
    decision.querySelector('[data-field="id"]').textContent = "#" + (link.getAttribute("data-id") || "");
    var box = decision.querySelector('[data-field="sources"]');
    box.textContent = "";
    (link.getAttribute("data-sources") || "").split(" ").forEach(function (code) {
      if (!code) return;
      var line = document.createElement("p");
      line.className = "decide-warning";
      var id = document.createElement("span");
      id.className = "id";
      id.textContent = code;
      line.append(sourceBefore, id, sourceAfter);
      box.append(line);
    });
    syncDecision();
    decision.showModal();
    form.elements["note"].focus();
  };

  if (canDecide) {
    var decisionForm = decision.querySelector("form");
    decisionForm.elements["status"].addEventListener("change", syncDecision);
    decision.querySelector("[data-cancel]").addEventListener("click", function () { decision.close(); });
    // No click handler closes it on the backdrop. A mouse selection that starts in the note and
    // ends over the backdrop sends its click to the dialog, and closing then would lose the note.
    // Esc and Cancel close it.
    // Esc closes it natively; either way, focus goes back to the link that opened it.
    decision.addEventListener("close", function () {
      if (decisionOpener && decisionOpener.focus) decisionOpener.focus();
    });
    document.addEventListener("click", function (e) {
      if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      var link = e.target.closest && e.target.closest("a.decide-link");
      if (!link) return;
      e.preventDefault();
      openDecision(link);
    });
  }

  // ---- the directive dialog (#322): the page's <dialog id="directive-dialog">, opened by a row's link ----
  // Each row of the directives list has its detail already in the page, in a
  // <template data-directive="CODE">. A click on the row's code or title (a.dir-link, with the code in
  // data-code) copies that template's content into the dialog with cloneNode, so no markup is made
  // from text. The copy holds the reaffirm and retire forms for an operator, which are plain POSTs.
  // No click handler closes the dialog on the backdrop, so a day typed or a box ticked in a form is
  // not lost to a stray click; Esc and the Close button close it, and focus goes back to the link.
  // With no HTMLDialogElement, or no template for the code, the link is left to navigate to the
  // directive's own page.
  var directive = document.getElementById("directive-dialog");
  var canShowDirective = !!directive && typeof HTMLDialogElement !== "undefined" && typeof directive.showModal === "function";
  var directiveOpener = null;
  var directivePagePrefix = "/ui/directives/";

  /**
   * Fills the directive dialog from the template of link's code and opens it modally. Returns false,
   * with nothing changed, when the dialog is already open or the page holds no template for the
   * code, so the caller lets the link navigate.
   */
  var openDirective = function (link) {
    if (directive.open) return false;
    var code = link.getAttribute("data-code");
    var tpl = null;
    document.querySelectorAll("template[data-directive]").forEach(function (t) {
      if (t.getAttribute("data-directive") === code) tpl = t;
    });
    if (!tpl || !tpl.content) return false;
    var body = directive.querySelector('[data-field="body"]');
    body.textContent = "";
    body.append(tpl.content.cloneNode(true));
    var heading = body.querySelector("h2");
    if (heading) heading.id = "directive-dialog-title"; // what the dialog is labelled by
    var href = link.getAttribute("href") || "";
    if (href.indexOf(directivePagePrefix) === 0) {
      directive.querySelector("[data-open-page]").setAttribute("href", href);
    }
    directiveOpener = link;
    directive.showModal();
    return true;
  };

  if (canShowDirective) {
    directive.querySelector("[data-close]").addEventListener("click", function () { directive.close(); });
    directive.addEventListener("close", function () {
      directive.querySelector('[data-field="body"]').textContent = "";
      if (directiveOpener && directiveOpener.focus) directiveOpener.focus();
    });
    document.addEventListener("click", function (e) {
      if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      var link = e.target.closest && e.target.closest("a.dir-link");
      if (link && openDirective(link)) e.preventDefault();
    });
  }

  // ---- the task page's tabs (#323): the nav of in-page links becomes a tab list ----
  // The page holds five <section class="tab-panel"> in order and a <nav class="tab-nav"> of links to
  // them. Here the nav gets role="tablist", each link role="tab" (aria-selected, aria-controls, one
  // tab stop) and each section role="tabpanel"; only the selected panel is shown, by `hidden`. The URL
  // hash picks the panel on load and on hashchange: a hash naming an element inside a panel (such as
  // #learning-12 or #lessons) selects that panel and scrolls to the element. A click or an arrow key
  // writes the hash with replaceState, so it adds no history entry and fires no hashchange. Arrow
  // Left and Right, Home and End move between tabs; Tab moves on into the panel. No storage, no fetch.
  var tabList = document.querySelector("nav.tab-nav");
  var tabPanels = Array.from(document.querySelectorAll("section.tab-panel"));
  var tabLinks = tabList ? Array.from(tabList.querySelectorAll('a[href^="#"]')) : [];
  var tabs = [];
  if (tabList && tabPanels.length && tabLinks.length) {
    tabList.setAttribute("role", "tablist");
    tabLinks.forEach(function (link) {
      var id = link.getAttribute("href").slice(1);
      var panel = document.getElementById(id);
      if (!panel || tabPanels.indexOf(panel) < 0) return; // a link to no panel stays a plain link
      link.id = "tab-" + id;
      link.setAttribute("role", "tab");
      link.setAttribute("aria-controls", id);
      panel.setAttribute("role", "tabpanel");
      panel.setAttribute("aria-labelledby", link.id);
      panel.tabIndex = 0; // so Tab reaches a panel that holds nothing focusable
      tabs.push({ id: id, link: link, panel: panel });
    });
  }

  /**
   * Selects the tab for the panel with this id: marks it, shows its panel and hides the others.
   * An id that is not a panel's selects the first tab.
   */
  var selectTab = function (id) {
    var chosen = tabs.filter(function (t) { return t.id === id; })[0] || tabs[0];
    tabs.forEach(function (t) {
      var on = t === chosen;
      t.link.setAttribute("aria-selected", on ? "true" : "false");
      t.link.tabIndex = on ? 0 : -1;
      t.panel.hidden = !on;
    });
    return chosen;
  };

  /** Reports whether a tab has been selected yet, so only the first load falls back to Overview. */
  var tabChosen = function () {
    return tabs.some(function (t) { return t.link.getAttribute("aria-selected") === "true"; });
  };

  /**
   * Selects the tab the URL hash points at, and scrolls to the element it names inside a panel. A
   * hash that names nothing inside a panel, such as the skip link's #main, leaves the selection
   * alone; with no tab chosen yet (the first load) the first tab, Overview, is selected.
   */
  var showHashTab = function () {
    var name = window.location.hash.slice(1);
    try { name = decodeURIComponent(name); } catch (err) { /* a malformed escape: use it as written */ }
    var target = name ? document.getElementById(name) : null;
    var panel = target && target.closest ? target.closest("section.tab-panel") : null;
    if (panel) selectTab(panel.id);
    else if (!tabChosen()) selectTab("");
    // The browser could not scroll to a target inside a hidden panel, so it is done here.
    if (target && panel && target !== panel) target.scrollIntoView();
  };

  if (tabs.length) {
    showHashTab();
    window.addEventListener("hashchange", showHashTab);
    tabList.addEventListener("click", function (e) {
      if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      var link = e.target.closest && e.target.closest('a[role="tab"]');
      if (!link) return;
      e.preventDefault();
      var chosen = selectTab(link.getAttribute("aria-controls"));
      window.history.replaceState(null, "", "#" + chosen.id);
    });
    tabList.addEventListener("keydown", function (e) {
      if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
      var at = tabs.findIndex(function (t) { return t.link === document.activeElement; });
      if (at < 0) return;
      var to = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 }[e.key];
      if (to === undefined) return;
      e.preventDefault();
      var next = selectTab(tabs[(to + tabs.length) % tabs.length].id);
      next.link.focus();
      window.history.replaceState(null, "", "#" + next.id);
    });
  }

  // ---- auto-refresh (#324): the dashboard, the tasks list and a task page reload on an interval ----
  // The server draws data-refresh on <body> (15, 30 or 60 seconds) from the settings cookie, and only
  // on those three pages, so this script never reads a cookie. Each tick reloads the page, which
  // keeps the URL and its hash, so the task tab stays. A tick is skipped, and the next one
  // scheduled, while the user is typing or has an unsaved change in a field, while a dialog is
  // open, or while the page is hidden. A hidden page pauses the timer; becoming visible again
  // starts a full interval, so the page never reloads the moment it is shown. A reload is not
  // motion, and nothing here animates.
  var refreshSeconds = (function () {
    var v = document.body.getAttribute("data-refresh");
    return v === "15" || v === "30" || v === "60" ? parseInt(v, 10) : 0;
  })();

  /**
   * Reports whether the page holds something a reload would lose: a field that has focus, a field
   * that differs from its default, or an open dialog. A field inside a dialog that is closed is
   * not counted, since a palette or dialog keeps what was typed after it closes.
   */
  var refreshBlocked = function () {
    if (typing(document.activeElement) || document.querySelector("dialog[open]")) return true;
    return Array.from(document.querySelectorAll("input, textarea, select")).some(function (el) {
      var dialog = el.closest("dialog");
      if (dialog && !dialog.open) return false;
      if (el.tagName === "SELECT") {
        if (el.multiple) {
          return Array.from(el.options).some(function (o) { return o.selected !== o.defaultSelected; });
        }
        // A single select with no option marked selected shows its first option, which then has
        // selected === true but defaultSelected === false. Comparing the index with the marked
        // option's (or 0 when none is marked) keeps that untouched select from blocking refresh.
        var options = Array.from(el.options);
        if (!options.length) return false;
        var marked = options.findIndex(function (o) { return o.defaultSelected; });
        return el.selectedIndex !== (marked < 0 ? 0 : marked);
      }
      if (el.type === "hidden") return false;
      if (el.type === "checkbox" || el.type === "radio") return el.checked !== el.defaultChecked;
      return el.value !== el.defaultValue;
    });
  };

  /**
   * Keeps the selected task tab across a reload. When the page has tabs and one is selected, but the
   * hash names nothing inside a panel (the skip link's #main, say), the hash is replaced with the
   * selected tab's, so the reload does not fall back to Overview. Path and query are kept, and no
   * history entry is added.
   */
  var keepTabForReload = function () {
    if (!tabs.length || !tabChosen()) return;
    var name = window.location.hash.slice(1);
    try { name = decodeURIComponent(name); } catch (err) { /* a malformed escape: use it as written */ }
    var target = name ? document.getElementById(name) : null;
    if (target && target.closest && target.closest("section.tab-panel")) return;
    var selected = tabs.filter(function (t) { return t.link.getAttribute("aria-selected") === "true"; })[0];
    window.history.replaceState(null, "", window.location.pathname + window.location.search + "#" + selected.id);
  };

  var refreshTimer = 0;
  var scheduleRefresh = function () {
    window.clearTimeout(refreshTimer);
    refreshTimer = window.setTimeout(function () {
      if (document.hidden || refreshBlocked()) {
        scheduleRefresh();
        return;
      }
      keepTabForReload();
      window.location.reload();
    }, refreshSeconds * 1000);
  };

  if (refreshSeconds > 0) {
    scheduleRefresh();
    document.addEventListener("visibilitychange", function () {
      if (document.hidden) window.clearTimeout(refreshTimer);
      else scheduleRefresh();
    });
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
    // a, r, d choose accepted, rejected or deferred in the focused card, or the first one, and move
    // to the note (#305). Where the card has a decision link the choice opens the dialog on it
    // (#321); otherwise it is chosen in the card's decide form. Nothing is sent: the operator
    // still submits.
    var pick = { a: "accepted", r: "rejected", d: "deferred" }[e.key];
    if (pick && !e.ctrlKey && !e.metaKey && !e.altKey && !typing(document.activeElement)) {
      if (canDecide && decision.open) return;
      var card = document.activeElement && document.activeElement.closest && document.activeElement.closest("article");
      var linkSel = '.decide-link[data-decide="' + pick + '"]';
      var link = (card && card.querySelector(linkSel)) || document.querySelector(linkSel);
      if (canDecide && link) {
        e.preventDefault();
        openDecision(link);
        return;
      }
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
