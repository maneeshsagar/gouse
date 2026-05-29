(function() {
  'use strict';

  var INTERACTIVE_SELECTOR = [
    'a[href]', 'button', 'input', 'select', 'textarea',
    '[role="button"]', '[role="link"]', '[role="menuitem"]',
    '[role="option"]', '[role="checkbox"]', '[role="radio"]',
    '[role="tab"]', '[role="textbox"]', '[role="combobox"]',
    '[role="searchbox"]', '[role="spinbutton"]',
    '[onclick]', '[contenteditable="true"]', '[contenteditable=""]'
  ].join(',');

  var vp = { w: window.innerWidth, h: window.innerHeight };
  var seen = new Set();
  var results = [];
  var idx = 0;

  function isVisible(el, rect) {
    if (rect.width === 0 || rect.height === 0) return false;
    var style = window.getComputedStyle(el);
    if (style.visibility === 'hidden' || style.display === 'none') return false;
    if (style.opacity === '0') return false;
    return true;
  }

  function inViewport(rect) {
    return rect.top < vp.h && rect.bottom > 0 &&
           rect.left < vp.w && rect.right > 0;
  }

  function getSelector(el) {
    if (el.id) return '#' + CSS.escape(el.id);
    var parts = [];
    var node = el;
    while (node && node.nodeType === 1 && node !== document.body) {
      var tag = node.tagName.toLowerCase();
      var siblings = node.parentNode ? node.parentNode.children : [];
      var sameTag = Array.from(siblings).filter(function(s) { return s.tagName === node.tagName; });
      if (sameTag.length > 1) {
        var pos = sameTag.indexOf(node) + 1;
        parts.unshift(tag + ':nth-of-type(' + pos + ')');
      } else {
        parts.unshift(tag);
      }
      node = node.parentNode;
    }
    return parts.join(' > ');
  }

  function trimText(s, max) {
    if (!s) return '';
    s = s.replace(/\s+/g, ' ').trim();
    return s.length > max ? s.slice(0, max) : s;
  }

  function isOccluded(el, rect) {
    var cx = Math.floor((rect.left + rect.right) / 2);
    var cy = Math.floor((rect.top + rect.bottom) / 2);
    if (cx < 0 || cy < 0 || cx >= vp.w || cy >= vp.h) return false;
    var top = document.elementFromPoint(cx, cy);
    return top !== null && !el.contains(top) && !top.contains(el);
  }

  var candidates = document.querySelectorAll(INTERACTIVE_SELECTOR);
  for (var i = 0; i < candidates.length; i++) {
    var el = candidates[i];
    if (seen.has(el)) continue;
    seen.add(el);

    var rect = el.getBoundingClientRect();
    if (!isVisible(el, rect)) continue;
    if (isOccluded(el, rect)) continue;

    var tag = el.tagName.toLowerCase();
    var role = el.getAttribute('role') || '';
    var text = trimText(el.innerText || el.textContent, 120);
    var placeholder = el.getAttribute('placeholder') || '';
    var href = el.getAttribute('href') || '';
    var value = el.value || '';
    var editable = tag === 'input' || tag === 'textarea' ||
                   tag === 'select' || el.isContentEditable ||
                   role === 'textbox' || role === 'combobox' || role === 'searchbox' || role === 'spinbutton';
    var clickable = tag === 'a' || tag === 'button' || !!el.onclick ||
                    role === 'button' || role === 'link' || role === 'menuitem' ||
                    role === 'option' || role === 'checkbox' || role === 'radio' || role === 'tab';

    // Stamp the element so click/input_text can find it by index later.
    el.setAttribute('data-gouse-index', idx);

    results.push({
      index: idx++,
      tag: tag,
      role: role,
      text: text,
      selector: getSelector(el),
      x: Math.round(rect.left),
      y: Math.round(rect.top),
      w: Math.round(rect.width),
      h: Math.round(rect.height),
      clickable: clickable,
      editable: editable,
      inViewport: inViewport(rect),
      placeholder: placeholder,
      href: href,
      value: value
    });
  }

  return JSON.stringify(results);
})()
