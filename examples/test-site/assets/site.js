/*
  Örnek Atölye — küçük sayfa davranışları.
  Parmak izi taşımayan normal bir betik: küçültme (minify) planında görünür.
*/
(function () {
  'use strict'

  // Mobil menü: düğme ile açılır, Escape ile kapanır.
  function setupNav() {
    var header = document.querySelector('[data-site-header]')
    var toggle = document.querySelector('[data-nav-toggle]')
    if (!header || !toggle) return

    function setOpen(open) {
      header.dataset.navOpen = open ? 'true' : 'false'
      toggle.setAttribute('aria-expanded', open ? 'true' : 'false')
    }

    toggle.addEventListener('click', function () {
      setOpen(toggle.getAttribute('aria-expanded') !== 'true')
    })

    document.addEventListener('keydown', function (event) {
      if (event.key === 'Escape' && toggle.getAttribute('aria-expanded') === 'true') {
        setOpen(false)
        toggle.focus()
      }
    })
  }

  // Alt bilgideki yıl; sunucu tarafı olmayan statik sayfada kullanışlı bir ayrıntı.
  function setupYear() {
    var node = document.querySelector('[data-year]')
    if (!node) return
    node.textContent = String(new Date().getFullYear())
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', function () {
      setupNav()
      setupYear()
    })
  } else {
    setupNav()
    setupYear()
  }
})()
