/*
 * ZeroStack contact form helper.
 * Include with: <script src="/_zerostack/form-helper.js" defer></script>
 * Reads <form data-zerostack-form> and sends it to the forms listener without a page reload.
 * No dependencies, no inline styles, no eval; safe on pages with a strict CSP.
 */
(function () {
  'use strict'
  if (window.__zerostackFormHelperLoaded) return
  window.__zerostackFormHelperLoaded = true

  var TOKEN_URL = '/_zerostack/form/token'
  var SEND_URL = '/_zerostack/form'
  var TURNSTILE_SCRIPT = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
  var texts = {
    en: { sent: 'Thank you. Your message has been sent.', failed: 'Your message could not be sent. Please try again.',
      unavailable: 'Your message could not be accepted right now and was not sent. Please try again a little later.' },
    tr: { sent: 'Teşekkürler. Mesajınız gönderildi.', failed: 'Mesajınız gönderilemedi. Lütfen yeniden deneyin.',
      unavailable: 'Mesajınız şu anda kabul edilemedi ve gönderilmedi. Lütfen biraz sonra yeniden deneyin.' }
  }
  var states = new WeakMap()
  var turnstilePromise = null

  function selectedTexts() {
    var lang = (document.documentElement.lang || 'en').toLowerCase()
    return lang.indexOf('tr') === 0 ? texts.tr : texts.en
  }

  function hidden(form, name) {
    var input = form.querySelector('input[name="' + name + '"]')
    if (!input) {
      input = document.createElement('input')
      input.type = 'hidden'
      input.name = name
      form.appendChild(input)
    }
    return input
  }

  function setHidden(form, name, value) {
    hidden(form, name).value = value
  }

  function removeHidden(form, name) {
    var input = form.querySelector('input[name="' + name + '"]')
    if (input && input.parentNode) input.parentNode.removeChild(input)
  }

  function statusElement(form) {
    if (form._zsStatus && form._zsStatus.parentNode) return form._zsStatus
    var el = form.querySelector('[data-form-status]')
    if (!el && form.parentNode) el = form.parentNode.querySelector('[data-form-status]')
    if (!el) el = document.querySelector('[data-form-status]')
    if (!el) {
      el = document.createElement('p')
      el.setAttribute('data-zerostack-status', '')
      if (form.parentNode) form.parentNode.insertBefore(el, form.nextSibling)
      else form.appendChild(el)
    }
    if (!el.hasAttribute('role')) el.setAttribute('role', 'status')
    form._zsStatus = el
    return el
  }

  function setStatus(form, message) {
    var el = statusElement(form)
    el.hidden = false
    el.textContent = message
  }

  // The buttons that could be pressed when the visitor sent the form. It is noted before the site's own
  // script runs: many switch their button off themselves and wait for a new page to bring it back.
  function noteButtons(event) {
    var form = event.target
    if (!form || form.nodeName !== 'FORM' || !form.hasAttribute('data-zerostack-form')) return
    var state = stateFor(form)
    if (state.b) return
    state.d = Array.prototype.filter.call(
      form.querySelectorAll('button[type="submit"], button:not([type]), input[type="submit"], input[type="image"]'),
      function (button) { return !button.disabled }
    )
  }

  function setBusy(state, busy) {
    state.b = busy
    for (var i = 0; i < state.d.length; i++) state.d[i].disabled = busy
  }

  // People do not see this field; programs that fill in everything do.
  function addTrap(form) {
    if (form.querySelector('input[name="_zs_trap"]')) return
    var box = document.createElement('div')
    box.hidden = true
    box.setAttribute('aria-hidden', 'true')
    var input = document.createElement('input')
    input.type = 'text'
    input.name = '_zs_trap'
    input.tabIndex = -1
    input.autocomplete = 'off'
    box.appendChild(input)
    form.appendChild(box)
  }

  function stateFor(form) {
    var state = states.get(form)
    if (!state) {
      state = { b: false, d: [], t: '', u: true, p: null, k: '', w: null, tt: '', q: [] }
      states.set(form, state)
    }
    return state
  }

  function fetchToken(state) {
    return fetch(TOKEN_URL, { cache: 'no-store', headers: { Accept: 'application/json' } }).then(function (response) {
      if (!response.ok) throw new Error('form.unavailable')
      return response.json()
    }).then(function (data) {
      if (!data || typeof data.token !== 'string' || !data.token) throw new Error('form.unavailable')
      state.t = data.token
      state.u = false
      state.k = typeof data.turnstile === 'string' ? data.turnstile : ''
      return data
    })
  }

  // The token is requested when the page opens, so a person is not "too fast" for the server.
  function prefetch(state) {
    if (state.p) return state.p
    state.p = fetchToken(state).then(function (data) {
      state.p = null
      return data
    }, function (err) {
      state.p = null
      throw err
    })
    return state.p
  }

  function ensureToken(state) {
    if (state.t && !state.u) return Promise.resolve()
    return prefetch(state)
  }

  function loadTurnstile() {
    if (window.turnstile && typeof window.turnstile.render === 'function') return Promise.resolve(window.turnstile)
    if (!turnstilePromise) {
      turnstilePromise = new Promise(function (resolve, reject) {
        var script = document.createElement('script')
        script.src = TURNSTILE_SCRIPT
        script.async = true
        script.onload = function () {
          if (window.turnstile && typeof window.turnstile.render === 'function') resolve(window.turnstile)
          else {
            turnstilePromise = null
            reject(new Error('form.challenge'))
          }
        }
        script.onerror = function () {
          turnstilePromise = null
          reject(new Error('form.challenge'))
        }
        ;(document.head || document.documentElement).appendChild(script)
      })
    }
    return turnstilePromise
  }

  function settleTurnstile(state, token, error) {
    state.tt = token || ''
    var ws = state.q
    state.q = []
    for (var i = 0; i < ws.length; i++) {
      clearTimeout(ws[i].timer)
      if (error && !token) ws[i].reject(new Error(error))
      else ws[i].resolve(state.tt)
    }
  }

  function waitForTurnstile(state) {
    if (state.tt) return Promise.resolve(state.tt)
    return new Promise(function (resolve, reject) {
      var waiter = { resolve: resolve, reject: reject }
      waiter.timer = setTimeout(function () {
        state.q = state.q.filter(function (w) { return w !== waiter })
        reject(new Error('form.challenge'))
      }, 30000)
      state.q.push(waiter)
    })
  }

  function renderTurnstile(form, state, key) {
    if (!key) return Promise.resolve()
    if (state.k === key && state.w !== null) return Promise.resolve()
    return loadTurnstile().then(function (turnstile) {
      if (state.k === key && state.w !== null) return
      var box = form.querySelector('[data-zerostack-turnstile]')
      if (!box) {
        box = document.createElement('div')
        box.setAttribute('data-zerostack-turnstile', '')
        form.appendChild(box)
      }
      state.k = key
      state.tt = ''
      state.w = turnstile.render(box, {
        sitekey: key,
        callback: function (token) { settleTurnstile(state, token) },
        'expired-callback': function () { resetTurnstile(state) },
        'error-callback': function () { settleTurnstile(state, '', 'form.challenge') }
      })
    })
  }

  function getTurnstileToken(form, state, key) {
    if (!key) return Promise.resolve('')
    if (state.tt) return Promise.resolve(state.tt)
    return renderTurnstile(form, state, key).then(function () { return waitForTurnstile(state) })
  }

  function resetTurnstile(state) {
    state.tt = ''
    if (state.w !== null && window.turnstile && typeof window.turnstile.reset === 'function') {
      try { window.turnstile.reset(state.w) } catch (err) { /* the next submit asks again */ }
    }
  }

  function send(form, state, tsToken) {
    addTrap(form)
    setHidden(form, '_zs_page', location.pathname)
    setHidden(form, '_zs_token', state.t)
    if (tsToken) setHidden(form, 'cf-turnstile-response', tsToken)
    else removeHidden(form, 'cf-turnstile-response')
    state.u = true
    var data = new URLSearchParams()
    new FormData(form).forEach(function (value, name) {
      if (typeof value === 'string') data.append(name, value)
    })
    return fetch(SEND_URL, {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/x-www-form-urlencoded' },
      body: data
    }).then(function (response) {
      return response.json().catch(function () { return null }).then(function (body) {
        if (response.ok && body && body.status === 'sent') return { ok: true, body: body }
        var code = body && body.error && typeof body.error.code === 'string' ? body.error.code : 'form.unavailable'
        return { ok: false, code: code, wait: Number(response.headers.get('Retry-After')) || 1, nt: body && typeof body.token === 'string' ? body.token : '' }
      })
    })
  }

  function onSubmit(event) {
    if (event.defaultPrevented) return
    var form = event.target
    if (!form || form.nodeName !== 'FORM' || !form.hasAttribute('data-zerostack-form')) return
    var state = stateFor(form)
    event.preventDefault()
    if (state.b) return
    var words = selectedTexts()
    var successText = form.getAttribute('data-success') || words.sent
    var errorText = form.getAttribute('data-error') || words.failed
    var redirect = form.getAttribute('data-redirect') || ''
    setBusy(state, true)

    function finish() {
      setBusy(state, false)
    }

    function showFailure(code) {
      resetTurnstile(state)
      var message = errorText
      if (!form.hasAttribute('data-error') && code === 'form.unavailable') message = words.unavailable
      setStatus(form, message)
      form.dispatchEvent(new CustomEvent('zerostack:failed', { bubbles: true, detail: { code: code || 'form.unavailable' } }))
    }

    function attempt(retried, waited) {
      // Without a token the message is held back for a look, which is better than lost.
      return ensureToken(state).catch(function () { state.t = '' }).then(function () {
        return state.k ? getTurnstileToken(form, state, state.k) : ''
      }).then(function (tsToken) {
        return send(form, state, tsToken)
      }).then(function (result) {
        // A refused token comes with the next one; retry once, and renew a used Turnstile token too.
        if (!result.ok && result.code === 'form.token' && !retried) {
          if (result.nt) {
            state.t = result.nt
            state.u = false
          } else {
            state.u = true
            state.t = ''
          }
          resetTurnstile(state)
          return attempt(true, waited)
        }
        // Many send at this moment: wait once, if it is short.
        if (!result.ok && result.code === 'form.busy' && !waited && result.wait <= 5) {
          state.u = !state.t
          return new Promise(function (resolve) { setTimeout(resolve, result.wait * 1000) })
            .then(function () { return attempt(retried, true) })
        }
        return result
      })
    }

    var leaving = false
    attempt(false, false).then(function (result) {
      if (result.ok) {
        resetTurnstile(state)
        setStatus(form, successText)
        form.dispatchEvent(new CustomEvent('zerostack:sent', { bubbles: true, detail: { response: result.body } }))
        // An empty form shows that it is done, and a second click does not send the same again.
        form.reset()
        if (redirect) {
          leaving = true
          window.location.assign(redirect)
        }
      } else {
        showFailure(result.code)
      }
    }, function (err) {
      showFailure(err && err.message === 'form.challenge' ? 'form.challenge' : 'form.unavailable')
    }).then(function () {
      finish()
      if (!leaving && state.u && state.t) prefetch(state).catch(function () {})
    }, finish)
  }

  function prepare(form) {
    var state = stateFor(form)
    addTrap(form)
    prefetch(state).then(function () {
      return state.k ? renderTurnstile(form, state, state.k) : null
    }).catch(function () { /* the submit asks again and shows the error there */ })
  }

  function start() {
    var forms = document.querySelectorAll('form[data-zerostack-form]')
    for (var i = 0; i < forms.length; i++) prepare(forms[i])
  }

  document.addEventListener('submit', noteButtons, true)
  document.addEventListener('submit', onSubmit, false)
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', start)
  else start()
})()
