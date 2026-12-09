// Copyright 2023-2026 Ant Investor Ltd
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Shop widget: a shop's public storefront embedded in its own site.
//
// It reads the catalogue commerce publishes for shops that opted in
// (GET {apiUrl}/shop/{slug}/catalogue) and posts the order form to the same
// guest checkout the shop's /shop/{slug} page uses. The page carries no
// credentials of any kind: the shop's opt-in is what makes it public, the
// buyer is identified by the name and contact they type, and payment
// happens on the hosted payment page checkout redirects to. Every element
// is built through the DOM, so shop text never becomes markup.
(function () {
  "use strict";

  var MAX_QUANTITY = 99;
  var QTY_PREFIX = "qty.";

  function el(tag, attrs, children) {
    var node = document.createElement(tag);
    Object.keys(attrs || {}).forEach(function (name) {
      var value = attrs[name];
      if (value === undefined || value === null || value === false) return;
      if (name === "text") {
        node.textContent = String(value);
      } else {
        node.setAttribute(name, value === true ? "" : String(value));
      }
    });
    (children || []).forEach(function (child) {
      if (child) node.appendChild(child);
    });
    return node;
  }

  function trimSlash(url) {
    return String(url || "").replace(/\/+$/, "");
  }

  // A fresh key per form: resubmitting the same form places one order.
  function newKey() {
    var alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
    var bytes = new Uint8Array(32);
    window.crypto.getRandomValues(bytes);
    var key = "";
    for (var i = 0; i < bytes.length; i++) key += alphabet.charAt(bytes[i] % alphabet.length);
    return key;
  }

  // checkoutAction resolves where the order form posts. Commerce answers
  // with an absolute address when it knows its public one; otherwise the
  // path is under the configured API address.
  function checkoutAction(apiUrl, checkoutUrl) {
    if (/^https:\/\//i.test(checkoutUrl)) return checkoutUrl;
    if (checkoutUrl.charAt(0) === "/") return trimSlash(apiUrl) + checkoutUrl;
    return trimSlash(apiUrl) + "/" + checkoutUrl;
  }

  function mediaUrl(base, id) {
    if (!base || !id) return "";
    return trimSlash(base) + "/" + encodeURIComponent(id);
  }

  function showMessage(root, className, text) {
    root.replaceChildren(el("div", { class: className, role: "alert" }, [
      el("p", { class: "ai-shop-error-message", text: text }),
    ]));
  }

  function renderItem(item, config, layawayOffered) {
    var image = mediaUrl(config.mediaBaseUrl, (item.media_ids || [])[0]);
    var rows = (item.variants || []).map(function (variant) {
      var label = variant.name || "Quantity";
      var price = el("span", { class: "ai-shop-card-price", text: variant.currency + " " + variant.amount });
      var control = variant.in_stock
        ? el("input", {
            class: "ai-shop-form-input ai-shop-qty",
            type: "number",
            name: variant.field,
            min: 0,
            max: MAX_QUANTITY,
            step: 1,
            inputmode: "numeric",
            placeholder: "0",
            "aria-label": "Quantity of " + item.name + " " + label,
          })
        : el("span", { class: "ai-shop-card-stock ai-shop-card-stock--out", text: "Out of stock" });
      return el("div", { class: "ai-shop-variant-row" }, [el("span", { text: label }), price, control]);
    });
    return el("section", { class: "ai-shop-card" }, [
      image ? el("img", { class: "ai-shop-card-image", src: image, alt: item.name, loading: "lazy" }) : null,
      el("div", { class: "ai-shop-card-body" }, [
        el("h3", { class: "ai-shop-card-name", text: item.name }),
        layawayOffered ? el("span", { class: "ai-shop-layaway-tag", text: "Layaway available" }) : null,
        item.description ? el("p", { class: "ai-shop-detail-description", text: item.description }) : null,
      ].concat(rows)),
    ]);
  }

  function field(id, label, input, hint) {
    return el("div", { class: "ai-shop-form-group" }, [
      el("label", { class: "ai-shop-form-label", for: id }, [
        document.createTextNode(label),
        hint ? el("span", { class: "ai-shop-hint", text: " " + hint }) : null,
      ]),
      input,
    ]);
  }

  var FREQUENCY_LABELS = { weekly: "Weekly", fortnightly: "Every two weeks", monthly: "Monthly" };
  var QUOTE_DELAY_MS = 350;

  function options(select, values, label, chosen) {
    select.replaceChildren.apply(select, values.map(function (value) {
      return el("option", { value: value, text: label(value), selected: String(value) === String(chosen) });
    }));
  }

  // renderSchedule lists a quoted plan's payments, the deposit first.
  function renderSchedule(schedule) {
    return el("ol", { class: "ai-shop-layaway-schedule" }, (schedule || []).map(function (entry) {
      return el("li", {}, [
        el("span", { class: "ai-shop-layaway-when",
          text: (entry.number === 1 ? "Deposit" : "Instalment " + entry.number) + " · " + entry.due }),
        el("span", { class: "ai-shop-layaway-amount", text: entry.amount }),
      ]);
    }));
  }

  // layawayChoice builds the "Pay with layaway" option of the order form.
  // The plan is quoted by commerce as the buyer changes the items or the
  // plan, so what is shown is what will be issued. Without a quote the
  // form still posts; the shop's page explains anything it refuses.
  function layawayChoice(form, uid, apiUrl, offer) {
    var full = el("input", { type: "radio", name: "ai-shop-plan", id: uid + "-plan-full", value: "full", checked: true });
    var layaway = el("input", { type: "radio", name: "ai-shop-plan", id: uid + "-plan-layaway", value: "layaway" });
    var teaser = el("span", { class: "ai-shop-layaway-teaser",
      text: "Reserve with a deposit and pay the rest in instalments." });
    var frequency = el("select", { class: "ai-shop-form-input", id: uid + "-layaway-frequency",
      name: "layaway_frequency", disabled: true });
    var count = el("select", { class: "ai-shop-form-input", id: uid + "-layaway-instalments",
      name: "layaway_instalments", disabled: true });
    options(frequency, offer.frequencies || [], function (f) { return FREQUENCY_LABELS[f] || f; }, "");
    options(count, offer.instalments || [], function (n) { return n + " payments"; }, "");
    var quote = el("div", { class: "ai-shop-layaway-quote", role: "status", "aria-live": "polite" });
    var details = el("div", { class: "ai-shop-layaway-options", hidden: true }, [
      el("div", { class: "ai-shop-layaway-pickers" }, [
        field(uid + "-layaway-frequency", "How often", frequency),
        field(uid + "-layaway-instalments", "Number of payments", count, "deposit included"),
      ]),
      quote,
    ]);
    var state = { latest: null, seq: 0, timer: 0 };

    function chosen() { return layaway.checked; }

    function showQuote(answer) {
      state.latest = answer;
      if (!answer.available) {
        teaser.textContent = answer.reason || "Layaway is not available for these items.";
        quote.replaceChildren(el("p", { class: "ai-shop-layaway-unavailable", text: teaser.textContent }));
        return;
      }
      teaser.textContent = answer.summary;
      var lines = [
        el("p", { class: "ai-shop-layaway-summary", text: answer.summary }),
        el("details", { class: "ai-shop-layaway-details" }, [
          el("summary", { text: "See the " + (answer.schedule || []).length + " payments" }),
          renderSchedule(answer.schedule),
        ]),
      ];
      if (answer.reserved_until) {
        lines.push(el("p", { class: "ai-shop-layaway-note",
          text: "Reserved for you until " + answer.reserved_until + ". The items are yours once the plan is paid in full." }));
      }
      var terms = answer.customer_can_cancel
        ? (answer.cancellation_fee_percent
          ? "You can cancel at any time; the shop keeps " + answer.cancellation_fee_percent + "% of what you have paid."
          : "You can cancel at any time and get back everything you paid.")
        : "Plans cannot be cancelled online; contact the shop.";
      if (answer.grace_days) terms += " A missed payment has " + answer.grace_days + " days of grace.";
      lines.push(el("p", { class: "ai-shop-layaway-note", text: terms }));
      quote.replaceChildren.apply(quote, lines);
    }

    function refresh() {
      clearTimeout(state.timer);
      state.timer = setTimeout(ask, QUOTE_DELAY_MS);
    }

    function ask() {
      var params = new URLSearchParams();
      var items = 0;
      Array.prototype.forEach.call(form.elements, function (input) {
        if (!input.name || input.name.indexOf(QTY_PREFIX) !== 0 || input.value === "") return;
        var quantity = Number(input.value);
        if (!Number.isInteger(quantity) || quantity <= 0 || quantity > MAX_QUANTITY) return;
        params.set(input.name, String(quantity));
        items += quantity;
      });
      if (items === 0) {
        state.latest = null;
        teaser.textContent = "Choose items to see the plan.";
        quote.replaceChildren(el("p", { class: "ai-shop-layaway-note", text: teaser.textContent }));
        return;
      }
      if (chosen() && frequency.value && count.value) {
        params.set("frequency", frequency.value);
        params.set("instalments", count.value);
      }
      var deposit = form.elements.namedItem("deposit");
      if (deposit && deposit.value) params.set("deposit", deposit.value);
      var seq = ++state.seq;
      quote.setAttribute("aria-busy", "true");
      fetch(checkoutAction(apiUrl, offer.quote_url) + "?" + params.toString(), {
        credentials: "omit", headers: { Accept: "application/json" },
      })
        .then(function (resp) {
          return resp.json().catch(function () { return {}; }).then(function (body) {
            if (resp.status === 429) throw new Error("Too many plan previews just now. Please try again in a minute.");
            if (!resp.ok) throw new Error(body.error || "The plan could not be worked out just now.");
            return body;
          });
        })
        .then(function (answer) {
          if (seq !== state.seq) return; // a newer question is on its way
          if (answer.offer) {
            options(frequency, answer.offer.frequencies || [], function (f) { return FREQUENCY_LABELS[f] || f; },
              answer.frequency || frequency.value);
            options(count, answer.offer.instalments || [], function (n) { return n + " payments"; },
              answer.instalments || count.value);
          }
          showQuote(answer);
        })
        .catch(function (err) {
          if (seq !== state.seq) return;
          state.latest = null;
          quote.replaceChildren(el("p", { class: "ai-shop-layaway-unavailable", text: err.message }));
        })
        .then(function () { if (seq === state.seq) quote.removeAttribute("aria-busy"); });
    }

    function toggle() {
      details.hidden = !chosen();
      frequency.disabled = count.disabled = !chosen();
      if (chosen()) ask();
    }

    full.addEventListener("change", toggle);
    layaway.addEventListener("change", toggle);
    frequency.addEventListener("change", refresh);
    count.addEventListener("change", refresh);
    form.addEventListener("input", function (event) {
      var name = event.target && event.target.name;
      if (chosen() && name && (name.indexOf(QTY_PREFIX) === 0 || name === "deposit")) refresh();
    });

    var section = el("fieldset", { class: "ai-shop-layaway" }, [
      el("legend", { class: "ai-shop-form-label", text: "How to pay" }),
      el("label", { class: "ai-shop-layaway-option", for: full.id }, [
        full, el("span", { class: "ai-shop-layaway-title", text: "Pay in full" }),
      ]),
      el("label", { class: "ai-shop-layaway-option", for: layaway.id }, [
        layaway,
        el("span", {}, [el("span", { class: "ai-shop-layaway-title", text: "Pay with layaway" }), teaser]),
      ]),
      details,
    ]);
    return {
      node: section,
      // problem says why the form may not be sent as chosen, or "".
      problem: function () {
        if (!chosen() || !state.latest) return "";
        return state.latest.available ? "" : (state.latest.reason || "Layaway is not available for these items.");
      },
    };
  }

  function render(root, config, catalogue) {
    var shop = catalogue.shop || {};
    var items = catalogue.items || [];
    if (items.length === 0) {
      showMessage(root, "ai-shop-empty", "This shop has nothing for sale right now.");
      return;
    }

    var uid = root.id || "ai-shop";
    var key = el("input", { type: "hidden", name: "key", value: newKey() });
    var problem = el("p", { class: "ai-shop-form-error", role: "alert", hidden: true });
    var submit = el("button", {
      class: "ai-shop-btn ai-shop-btn--primary ai-shop-btn--block",
      type: "submit",
      text: "Continue to payment",
    });

    var details = [
      field(uid + "-name", "Name", el("input", {
        class: "ai-shop-form-input", id: uid + "-name", name: "name",
        autocomplete: "name", required: true, maxlength: 100,
      })),
      field(uid + "-contact", "Email or phone", el("input", {
        class: "ai-shop-form-input", id: uid + "-contact", name: "contact",
        autocomplete: "email", required: true, maxlength: 254,
      }), "for your receipt and order updates"),
    ];
    if (shop.instalments) {
      var hint = "optional. Leave empty to pay in full";
      if (shop.min_deposit_percent) hint += "; at least " + shop.min_deposit_percent + "% of the order";
      details.push(field(uid + "-deposit", "Pay now (" + shop.currency + ")", el("input", {
        class: "ai-shop-form-input", id: uid + "-deposit", name: "deposit", inputmode: "decimal",
      }), hint));
    }

    // A plain form post: the browser follows checkout's redirect to the
    // payment page, or shows the shop's page with what needs fixing.
    var form = el("form", {
      class: "ai-shop-form",
      method: "post",
      action: checkoutAction(config.apiUrl, shop.checkout_url || ""),
      target: "_top",
      novalidate: true,
    }, [
      key,
      el("div", { class: "ai-shop-grid" }, items.map(function (item) {
        return renderItem(item, config, !!shop.layaway);
      })),
    ]);
    var plan = shop.layaway ? layawayChoice(form, uid, config.apiUrl, shop.layaway) : null;
    form.appendChild(el("section", { class: "ai-shop-checkout-section" }, [
      el("h3", { class: "ai-shop-checkout-section-title", text: "Your details" }),
    ].concat(details, [plan ? plan.node : null, problem, submit])));

    form.addEventListener("submit", function (event) {
      var chosen = 0;
      var valid = true;
      Array.prototype.forEach.call(form.elements, function (input) {
        if (!input.name || input.name.indexOf(QTY_PREFIX) !== 0 || input.value === "") return;
        var quantity = Number(input.value);
        if (!Number.isInteger(quantity) || quantity < 0 || quantity > MAX_QUANTITY) valid = false;
        else chosen += quantity;
      });
      var message = "";
      if (!valid) message = "Quantities must be whole numbers between 0 and " + MAX_QUANTITY + ".";
      else if (chosen === 0) message = "Choose at least one item.";
      else if (!form.reportValidity()) message = "Enter your name and an email address or phone number.";
      else if (plan && plan.problem()) message = plan.problem();
      if (message) {
        event.preventDefault();
        problem.textContent = message;
        problem.hidden = false;
        return;
      }
      problem.hidden = true;
      submit.disabled = true; // one order per click
    });

    // Back from the payment page: the form may be sent again as a new order.
    window.addEventListener("pageshow", function (event) {
      if (!event.persisted) return;
      key.value = newKey();
      submit.disabled = false;
    });

    root.replaceChildren(
      el("div", { class: "ai-shop-grid-header" }, [
        el("h2", { class: "ai-shop-grid-title", text: shop.name || "" }),
        shop.description ? el("p", { class: "ai-shop-detail-description", text: shop.description }) : null,
      ]),
      form
    );
  }

  function mount(root) {
    var config;
    try {
      config = JSON.parse(root.getAttribute("data-config") || "{}");
    } catch (e) {
      config = {};
    }
    if (!config.apiUrl || !config.slug) {
      showMessage(root, "ai-shop-error", "This shop is not set up: it needs apiUrl and slug.");
      return;
    }
    root.replaceChildren(el("div", { class: "ai-shop-loading" }, [
      el("div", { class: "ai-shop-spinner", "aria-hidden": "true" }),
      el("p", { class: "ai-shop-loading-text", text: "Loading the shop" }),
    ]));

    var url = trimSlash(config.apiUrl) + "/shop/" + encodeURIComponent(config.slug) + "/catalogue";
    fetch(url, { credentials: "omit", headers: { Accept: "application/json" } })
      .then(function (resp) {
        if (resp.status === 404) throw new Error("This shop is not available.");
        if (resp.status === 429) throw new Error("Too many visits just now. Please try again in a minute.");
        if (!resp.ok) throw new Error("This shop could not be loaded just now. Please try again shortly.");
        return resp.json();
      })
      .then(function (catalogue) { render(root, config, catalogue); })
      .catch(function (err) {
        showMessage(root, "ai-shop-error", err && err.message ? err.message : "This shop could not be loaded.");
      });
  }

  function init() {
    Array.prototype.forEach.call(document.querySelectorAll(".ai-shop-widget[data-config]"), mount);
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", init);
  else init();
})();
