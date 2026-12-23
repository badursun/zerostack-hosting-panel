/*
  Örnek Atölye — galeri süzgeci.
  Parmak izli bir varlık: adı değişmediği için tarayıcıda uzun süre önbellekte kalabilir.
*/
(function () {
  'use strict'

  function setupGallery() {
    var buttons = Array.prototype.slice.call(document.querySelectorAll('[data-gallery-filter]'))
    var items = Array.prototype.slice.call(document.querySelectorAll('[data-gallery-item]'))
    if (!buttons.length || !items.length) return

    function show(filter) {
      items.forEach(function (item) {
        var tags = (item.getAttribute('data-gallery-item') || '').split(/\s+/)
        item.hidden = filter !== 'all' && tags.indexOf(filter) === -1
      })
      buttons.forEach(function (button) {
        button.setAttribute('aria-pressed', button.getAttribute('data-gallery-filter') === filter ? 'true' : 'false')
      })
    }

    buttons.forEach(function (button) {
      button.addEventListener('click', function () {
        show(button.getAttribute('data-gallery-filter') || 'all')
      })
    })

    show('all')
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', setupGallery)
  } else {
    setupGallery()
  }
})()
