// «USB-носители»: switches OS preparation and BIOS vendor instruction tabs.
(function () {
  'use strict';
  var groups = document.querySelectorAll('.usb-tabs[data-tabgroup]');
  for (var i = 0; i < groups.length; i++) {
    (function (group) {
      var name = group.getAttribute('data-tabgroup');
      var buttons = group.querySelectorAll('.usb-tab[data-tab]');
      for (var j = 0; j < buttons.length; j++) {
        buttons[j].addEventListener('click', function () {
          var target = this.getAttribute('data-tab');
          for (var k = 0; k < buttons.length; k++) {
            var active = buttons[k] === this;
            buttons[k].classList.toggle('is-active', active);
            buttons[k].setAttribute('aria-selected', active ? 'true' : 'false');
          }
          var panels = document.querySelectorAll('.usb-panel[data-tabgroup="' + name + '"]');
          for (var m = 0; m < panels.length; m++) {
            panels[m].hidden = panels[m].getAttribute('data-panel') !== target;
          }
        });
      }
    })(groups[i]);
  }
})();
