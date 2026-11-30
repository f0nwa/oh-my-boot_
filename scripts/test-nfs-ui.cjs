const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');

(async () => {
  const directory = process.argv[2];
  const posts = [];
  const server = http.createServer((req, res) => {
    if (req.method === 'POST') {
      let body = '';
      req.on('data', chunk => { body += chunk; });
      req.on('end', () => {
        posts.push({ path: req.url, body: new URLSearchParams(body) });
        res.writeHead(303, { Location: '/admin-ru.html' });
        res.end();
      });
      return;
    }
    const file = path.join(directory, new URL(req.url, 'http://localhost').pathname);
    if (!fs.existsSync(file) || !fs.statSync(file).isFile()) { res.writeHead(404); res.end(); return; }
    const type = file.endsWith('.js') ? 'text/javascript' : file.endsWith('.css') ? 'text/css' : 'text/html';
    res.writeHead(200, { 'Content-Type': type + '; charset=utf-8' });
    res.end(fs.readFileSync(file));
  });

  const browser = await chromium.launch({ headless: true, executablePath: process.env.OMB_CHROMIUM_EXECUTABLE });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));

  try {
    const context = await browser.newContext();
    const page = await context.newPage();
    page.setDefaultTimeout(3000);
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    const base = 'http://127.0.0.1:' + server.address().port;

    for (const theme of ['light', 'dark']) {
      for (const { width, height } of [{ width: 1280, height: 900 }, { width: 390, height: 844 }]) {
        for (const lang of ['ru', 'en']) {
          await page.setViewportSize({ width, height });
          await page.goto(base + '/admin-' + lang + '.html');
          await page.evaluate(t => document.documentElement.dataset.theme = t, theme);

          // 1. Verify no <details> or <summary> anywhere in main
          const detailsCount = await page.locator('main details, main summary').count();
          assert.equal(detailsCount, 0, 'No <details> or <summary> allowed in main');

          // 2. Verify Connect Storage dropdown button
          const connectBtn = page.locator('.storage-connect-wrap > .btn');
          assert.equal(await connectBtn.isVisible(), true, 'Connect storage button is visible');
          
          const popover = page.locator('#storage-connect-menu');
          assert.equal(await popover.isVisible(), false, 'Menu popover initially closed');

          // Open dropdown popover
          await connectBtn.click();
          assert.equal(await popover.isVisible(), true, 'Clicking button opens popover');

          const smbItem = popover.locator('[data-smb-add]');
          const nfsItem = popover.locator('[data-nfs-add]');
          assert.equal(await smbItem.isVisible(), true, 'SMB option visible');
          assert.equal(await nfsItem.isVisible(), true, 'NFS option visible');

          // Click NFS option -> opens #nfs-create-dialog
          await nfsItem.click();
          assert.equal(await popover.isVisible(), false, 'Popover closes when option clicked');
          
          const nfsDialog = page.locator('#nfs-create-dialog');
          assert.equal(await nfsDialog.isVisible(), true, 'NFS dialog opened');
          
          const versionSelect = nfsDialog.locator('select[name="version"]');
          assert.equal(await versionSelect.inputValue(), '4.1', 'NFSv4.1 selected by default');

          const nfsSubmitBtn = nfsDialog.locator('[data-nfs-submit]');
          assert.equal(await nfsSubmitBtn.isDisabled(), true, 'NFS submit button initially disabled');

          const nfsServerInput = nfsDialog.locator('input[name="server"]');
          const nfsPathInput = nfsDialog.locator('input[name="export_path"]');
          await nfsServerInput.fill('nas.example.com');
          assert.equal(await nfsSubmitBtn.isDisabled(), true, 'NFS submit button disabled with server only');
          await nfsPathInput.fill('/volume1/iso');
          assert.equal(await nfsSubmitBtn.isDisabled(), false, 'NFS submit button enabled with required fields');
          await nfsServerInput.fill('   ');
          assert.equal(await nfsSubmitBtn.isDisabled(), true, 'NFS submit button disabled with blank server');
          
          // Close NFS dialog
          await nfsDialog.locator('[data-close-dialog]').click();
          assert.equal(await nfsDialog.isVisible(), false, 'NFS dialog closed on cancel');

          // Open dropdown again and click SMB -> opens #smb-create-dialog
          await connectBtn.click();
          await smbItem.click();
          const smbDialog = page.locator('#smb-create-dialog');
          assert.equal(await smbDialog.isVisible(), true, 'SMB dialog opened');
          const smbSubmitBtn = smbDialog.locator('[data-smb-submit]');
          assert.equal(await smbSubmitBtn.isDisabled(), true, 'SMB submit button initially disabled');
          const smbPathInput = smbDialog.locator('input[name="path"]');
          const smbUserInput = smbDialog.locator('input[name="username"]');
          const smbPwInput = smbDialog.locator('input[name="password"]');
          await smbPathInput.fill('//nas/share');
          await smbUserInput.fill('user1');
          assert.equal(await smbSubmitBtn.isDisabled(), true, 'SMB submit button disabled without password');
          await smbPwInput.fill('pass123');
          assert.equal(await smbSubmitBtn.isDisabled(), false, 'SMB submit button enabled with required fields');
          await smbDialog.locator('[data-close-dialog]').click();
          assert.equal(await smbDialog.isVisible(), false, 'SMB dialog closed on cancel');

          // 3. Verify Table rendering for NFS row if present
          const nfsRow = page.locator('tr:has-text("NFS")').first();
          if (await nfsRow.count() > 0) {
            const rowMenuBtn = nfsRow.locator('[data-row-menu]');
            assert.equal(await rowMenuBtn.isVisible(), true, 'NFS row has menu button');
            await rowMenuBtn.click();
            
            const rowMenu = page.locator('.row-menu-popover:visible');
            assert.equal(await rowMenu.count() > 0, true, 'Row menu opened');

            const retryBtn = rowMenu.locator('[data-nfs-retry-id]');
            if (await retryBtn.count() > 0) {
              await retryBtn.click();
              const retryDialog = page.locator('#nfs-retry-dialog');
              assert.equal(await retryDialog.isVisible(), true, 'NFS retry dialog opened');
              await retryDialog.locator('[data-close-dialog]').click();
            }

            const renameBtn = rowMenu.locator('[data-storage-rename-id]');
            if (await renameBtn.count() > 0) {
              await renameBtn.click();
              const renameDialog = page.locator('#storage-rename-dialog');
              assert.equal(await renameDialog.isVisible(), true, 'Storage rename dialog opened');
              const nameInput = renameDialog.locator('#storage-rename-name');
              const saveBtn = renameDialog.locator('[data-storage-rename-save]');
              assert.equal(await nameInput.isVisible(), true, 'Rename name input visible');
              assert.equal(await saveBtn.isDisabled(), true, 'Save button initially disabled');

              // Type new name -> becomes enabled
              await nameInput.fill('Changed Name');
              assert.equal(await saveBtn.isDisabled(), false, 'Save button enabled when name changed');

              // Empty or spaces only -> becomes disabled
              await nameInput.fill('   ');
              assert.equal(await saveBtn.isDisabled(), true, 'Save button disabled on empty name');

              // Restore original name -> becomes disabled
              const originalName = (await renameBtn.getAttribute('data-storage-rename-name')) || '';
              await nameInput.fill(originalName);
              assert.equal(await saveBtn.isDisabled(), true, 'Save button disabled when restored to original');

              await renameDialog.locator('[data-close-dialog]').click();
              assert.equal(await renameDialog.isVisible(), false, 'Storage rename dialog closed');
            }
          }
        }
      }
    }

    const operation = { id: 'task:nfs-test', title: 'Connect NFS storage' };
    let submissions = 0;
    let polls = 0;
    await page.route('**/images/nfs', async (route) => {
      const req = route.request();
      assert.equal(req.method(), 'POST');
      assert.equal(req.headers().accept, 'application/json');
      assert.equal(new URLSearchParams(req.postData()).get('export_path'), '/volume1/iso');
      submissions++;
      if (submissions === 1) {
        await route.fulfill({ status: 409, json: { error: 'Storage is already connecting' } });
        return;
      }
      await route.fulfill({
        status: 202,
        headers: { Location: '/admin-en.html?message=Accepted' },
        json: { operation },
      });
    });
    await page.route('**/api/operations', async (route) => {
      const watching = new URL(page.url()).searchParams.get('operation') === operation.id;
      if (watching) polls++;
      const running = watching && polls === 1;
      await route.fulfill({
        json: {
          signature: running ? 'nfs-running' : 'nfs-idle',
          active_count: running ? 1 : 0,
          queued_count: 0,
          items: watching ? [{
            ...operation,
            state: running ? 'running' : 'done',
            stage_label: 'Mounting NFS',
            detail: 'NFS connected',
          }] : [],
        },
      });
    });

    await page.goto(base + '/admin-en.html');
    const dialog = page.locator('#nfs-create-dialog');
    const submit = dialog.locator('[data-nfs-submit]');
    const openNFS = async () => {
      await page.locator('.storage-connect-wrap > .btn').click();
      await page.locator('[data-nfs-add]').click();
      await dialog.locator('[name="server"]').fill('nas.example.com');
      await dialog.locator('[name="export_path"]').fill('/volume1/iso');
    };
    await openNFS();
    await submit.click();
    const error = dialog.locator('[role="alert"]');
    await error.waitFor({ state: 'visible' });
    assert.equal(await error.textContent(), 'Storage is already connecting');
    await dialog.locator('[data-close-dialog]').click();
    await openNFS();
    assert.equal(await error.isVisible(), false);
    await submit.click();
    await page.getByText('Mounting NFS', { exact: true }).waitFor({ state: 'visible' });
    await page.waitForURL((url) => url.searchParams.get('message') === 'NFS connected');
    assert.equal(submissions, 2);
    assert.equal(polls, 2);
    assert.equal(new URL(page.url()).searchParams.has('operation'), false);

    assert.equal(errors.length, 0, 'No console errors: ' + errors.join('; '));
    console.log('NFS_UI_BROWSER_TESTS_PASS');
  } finally {
    await browser.close();
    server.close();
  }
})();
