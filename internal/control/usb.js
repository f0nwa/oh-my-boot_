// «USB-носители»: keeps the summary in step with the chosen image and loader.
// The page works without this script; the server renders the same summary.
(function () {
  'use strict';
  var form = document.getElementById('usb');
  if (!form) return;
  var operation = document.getElementById('usb-operation');
  var submit = form.querySelector('button.usb-download');
  function text(id, s) { document.getElementById(id).textContent = s; }
  function update() {
    var image = form.querySelector('input[name=profile_id]:checked');
    var loader = form.querySelector('input[name=loader]:checked');
    if (!image || !loader) return;
    text('usb-image', image.dataset.title);
    text('usb-loader', loader.dataset.title);
    text('usb-archive', 'omb-uefica-' + image.value + '-' + loader.value + '.zip');
    var size = image.dataset[loader.value];
    const matches = operation && operation.dataset.profile === image.value && operation.dataset.loader === loader.value;
    const state = matches ? operation.dataset.state : '';
    text('usb-size', size ? size + ' · ' + form.dataset.cached : state === 'done' ? form.dataset.cached : form.dataset.build);
    if (operation) operation.hidden = !matches;
    if (submit) submit.hidden = ['queued', 'running', 'done'].includes(state);
  }
  form.addEventListener('change', update);
  update();

  if (operation && window.OMB && typeof window.OMB.watchOperation === 'function' &&
      ['queued', 'running'].includes(operation.dataset.state)) {
    const status = operation.querySelector('[role="status"]');
    const download = document.getElementById('usb-operation-download');
    window.OMB.watchOperation(operation.dataset.id, (result) => {
      operation.dataset.state = result.state;
      status.textContent = result.error || (result.state === 'canceled' ? operation.dataset.canceled :
        result.detail || result.stage_label || result.title);
      const action = (result.actions || []).find((action) => action.kind === 'download');
      if (result.state === 'done' && action) {
        download.href = action.href;
        download.download = '';
        download.hidden = false;
      }
      update();
    }, () => {
      operation.dataset.state = 'error';
      status.textContent = operation.dataset.failed;
      update();
    });
  }
})();
