// Fletch static search client. Mirrors search/index.go: change both together.
// fletchSearch.search(query, limit) resolves to results
// {url, title, meta, score, excerpt (escaped HTML with <mark>), parts}.
// [data-fletch-search] (an <input> + [data-fletch-search-results]) auto-binds.
(function () {
  "use strict";
  var K1 = 1.2, B = 0.75, PREFIX = 0.5, MIN_PREFIX = 2, WORDS = 30, LEAD = 5;
  var me = document.currentScript;
  var dir = new URL(".", me && me.src ? me.src : location.origin + "/_search/");
  var cache = {};

  function load(name) {
    if (!cache[name]) {
      cache[name] = fetch(new URL(name, dir)).then(function (r) {
        if (!r.ok) throw new Error("fletch search: " + name + ": " + r.status);
        return r.json();
      });
      cache[name].catch(function () { delete cache[name]; });
    }
    return cache[name];
  }

  function spans(s) {
    var re = /[\p{L}\p{N}]+/gu, out = [], m;
    while ((m = re.exec(s))) out.push([m.index, m.index + m[0].length]);
    return out;
  }

  function tokens(s) {
    var out = [];
    spans(s).forEach(function (sp) {
      var t = s.slice(sp[0], sp[1]).toLowerCase();
      if (out.indexOf(t) < 0) out.push(t);
    });
    return out;
  }

  function factor(term, q) {
    if (term === q) return 1;
    if (Array.from(q).length >= MIN_PREFIX && term.lastIndexOf(q, 0) === 0) return PREFIX;
    return 0;
  }

  var ESC = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&#34;", "'": "&#39;" };
  function esc(s) { return s.replace(/[&<>"']/g, function (c) { return ESC[c]; }); }

  // excerpt returns [text, marked] parts around the best window of matches.
  function excerpt(text, q) {
    var sp = spans(text), hit = [], i, j;
    if (!sp.length) return [];
    for (i = 0; i < sp.length; i++) {
      var w = text.slice(sp[i][0], sp[i][1]).toLowerCase();
      hit[i] = 0;
      for (j = 0; j < q.length; j++) if (factor(w, q[j])) { hit[i] = j + 1; break; }
    }
    var start = 0, best = -1;
    for (i = 0; i < hit.length; i++) {
      if (!hit[i]) continue;
      var s = Math.max(0, i - LEAD), seen = {}, distinct = 0, count = 0;
      for (j = s; j < Math.min(s + WORDS, hit.length); j++) {
        if (!hit[j]) continue;
        count++;
        if (!seen[hit[j]]) { seen[hit[j]] = 1; distinct++; }
      }
      if (distinct * 1000 + count > best) { start = s; best = distinct * 1000 + count; }
    }
    var end = Math.min(start + WORDS, sp.length), parts = [];
    if (start > 0) parts.push(["… ", false]);
    for (i = start; i < end; i++) {
      if (i > start) parts.push([text.slice(sp[i - 1][1], sp[i][0]), false]);
      parts.push([text.slice(sp[i][0], sp[i][1]), !!hit[i]]);
    }
    if (end < sp.length) parts.push([" …", false]);
    return parts;
  }

  function search(query, limit) {
    var q = tokens(String(query));
    return load("index.json").then(function (ix) {
      if (ix.v !== 1) throw new Error("fletch search: unsupported index version " + ix.v);
      if (!q.length || !ix.d.length) return [];
      var keys = [];
      if (ix.s) q.forEach(function (t) {
        var k = t.codePointAt(0).toString(16);
        if (ix.s.indexOf(k) >= 0 && keys.indexOf(k) < 0) keys.push(k);
      });
      return Promise.all(keys.map(function (k) { return load("t-" + k + ".json"); })).then(function (shards) {
        return rank(ix, ix.t ? [ix.t] : shards, q, limit);
      });
    });
  }

  function rank(ix, maps, q, limit) {
    var n = ix.d.length, scores = {}, hits = {}, out = [], d;
    function idf(ps) { var df = ps.length / 2; return Math.log(1 + (n - df + 0.5) / (df + 0.5)); }
    function bf(s, t) { return tokens(s).reduce(function (f, w) { return Math.max(f, factor(w, t)); }, 0); }
    q.forEach(function (t) {
      var best = {}, m = [], cap = Infinity, ex = 0;
      maps.forEach(function (terms) {
        Object.keys(terms).forEach(function (term) {
          var f = factor(term, t), v;
          if (!f) return;
          m.push([f, terms[term], v = idf(terms[term])]);
          cap = Math.min(cap, v);
          if (f === 1) ex = v;
        });
      });
      if (ex) cap = ex;
      m.forEach(function (x) {
        var ps = x[1], w0 = x[0] * Math.min(x[2], cap);
        for (var i = 0; i < ps.length; i += 2) {
          var w = ps[i + 1], s = w0 * w * (K1 + 1) / (w + K1 * (1 - B + B * ix.d[ps[i]].l / ix.a));
          if (!(best[ps[i]] >= s)) best[ps[i]] = s;
        }
      });
      for (d in best) {
        var u = ix.d[d].u.replace(/\/+$/, ""), boost = bf(ix.d[d].t, t) + bf(u.slice(u.lastIndexOf("/") + 1), t);
        scores[d] = (scores[d] || 0) + (best[d] + boost * cap * (K1 + 1));
        hits[d] = (hits[d] || 0) + 1;
      }
    });
    for (d in scores) {
      if (hits[d] === q.length) out.push({ id: +d, url: ix.d[d].u, title: ix.d[d].t, meta: ix.d[d].m || {}, score: scores[d] });
    }
    out.sort(function (a, b) { return b.score - a.score || (a.url < b.url ? -1 : a.url > b.url ? 1 : 0); });
    if (limit > 0) out = out.slice(0, limit);
    return Promise.all(out.map(function (r) {
      var doc = ix.d[r.id];
      var text = typeof doc.x === "string" ? Promise.resolve(doc.x)
        : load("x-" + (doc.c || 0) + ".json").then(function (c) { return c[r.id] || ""; });
      return text.then(function (t) {
        r.parts = excerpt(t, q);
        r.excerpt = r.parts.map(function (p) { return p[1] ? "<mark>" + esc(p[0]) + "</mark>" : esc(p[0]); }).join("");
        delete r.id;
        return r;
      });
    }));
  }

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text) e.textContent = text;
    return e;
  }

  function item(r) {
    var li = el("li", "fletch-search-result"), a = el("a", "", r.title || r.url), p = el("p", "fletch-search-excerpt");
    a.href = r.url;
    r.parts.forEach(function (part) { p.appendChild(part[1] ? el("mark", "", part[0]) : document.createTextNode(part[0])); });
    li.append(a, p);
    return li;
  }

  function bind(root) {
    var input = root.querySelector("input"), list = root.querySelector("[data-fletch-search-results]");
    if (!input || !list) return;
    var timer, seq = 0, limit = parseInt(root.getAttribute("data-limit"), 10) || 10;
    function run() {
      var my = ++seq, q = input.value;
      if (!q.trim()) { list.replaceChildren(); list.hidden = true; return; }
      search(q, limit).then(function (rs) {
        if (my !== seq) return;
        list.replaceChildren.apply(list, rs.length ? rs.map(item)
          : [el("li", "fletch-search-empty", root.getAttribute("data-empty") || "No results")]);
        list.hidden = false;
        root.dispatchEvent(new CustomEvent("fletch-search", { detail: { query: q, results: rs } }));
      }, function (err) { if (my === seq) console.error(err); });
    }
    input.addEventListener("input", function () { clearTimeout(timer); timer = setTimeout(run, 120); });
  }

  window.fletchSearch = { search: search };
  function init() { document.querySelectorAll("[data-fletch-search]").forEach(bind); }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
