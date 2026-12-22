import { chromium } from 'playwright';
import { expect } from '@playwright/test';

const browser = await chromium.launch({ headless: true });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  // Prevent a future UI integration from calling external services in this fixture.
  await page.route('**/*', (route) => {
    const url = new URL(route.request().url());
    if (url.origin === process.env.CULLY_BROWSER_URL || url.protocol === 'data:') return route.continue();
    return route.abort();
  });
  await page.goto(process.env.CULLY_BROWSER_URL);
  await page.getByLabel('Cully access code').fill(process.env.CULLY_BROWSER_CODE);
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.locator('a[href="#/new"]:visible').first().click()
  await expect(page).toHaveURL(/#\/new$/);
  await expect(page.getByLabel('Task', { exact: true })).toBeVisible();
  await page.getByLabel('Task', { exact: true }).fill('Browser fixture: inspect the example file');
  await page.getByRole('button', { name: 'Start task', exact: true }).click();
  await expect(page).toHaveURL(/#\/task\/[^/]+$/);
  await expect(page.getByRole('log', { name: 'Conversation' }).getByText('working', { exact: true })).toBeVisible({ timeout: 20000 });
  await page.reload();
  await expect(page.getByRole('log', { name: 'Conversation' }).getByText('working', { exact: true })).toBeVisible();
  expect(errors).toEqual([]);
  console.log('PASS: desktop sign-in, task creation, streamed reply and reload');
} finally {
  await browser.close();
}
