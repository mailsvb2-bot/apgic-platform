import {specialistWorkspaceFixture} from "./specialist-workspace-fixture";
import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

test("public HTML is not served with an immutable one-year cache", async ({ request }) => {
  for (const path of ["/", "/specialist", "/organization", "/update"]) {
    const response = await request.get(path);
    expect(response.ok()).toBeTruthy();
    const cacheControl = response.headers()["cache-control"] ?? "";
    expect(cacheControl).not.toContain("s-maxage=31536000");
    expect(cacheControl.toLowerCase()).toContain("no-store");
  }
});

test("search proof tools are not exposed when deployed API disallows conformance", async ({ page }) => {
  await page.route("**/v1/meta", async (route) => {
    const response = await route.fetch();
    const data = (await response.json()) as Record<string, unknown>;
    await route.fulfill({ response, json: { ...data, conformance_provider_events: false } });
  });
  await page.goto("/");
  await page.getByLabel("С чем нужна помощь").fill("Плохо сплю");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();
  await page.getByRole("checkbox", { name: "Сон" }).check();
  await page.getByRole("button", { name: "Подтвердить и показать специалистов" }).click();
  await expect(page.getByRole("heading", { level: 3, name: "Марина Лебедева" })).toBeVisible();
  await expect(page.getByText("Проверка каталога и поисковой проекции")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Сбросить поисковый индекс" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Восстановить поиск из каталога" })).toHaveCount(0);
});

test("browser session reuses one canonical Identity across HelpIntents", async ({ page, context }) => {
  await page.goto("/");

  const identities = await page.evaluate(async () => {
    async function create(freeText: string) {
      const response = await fetch("/v1/help-intents", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ free_text: freeText }),
      });
      if (!response.ok) {
        throw new Error("help intent create failed");
      }
      return response.json() as Promise<{ id: string; client_identity_id: string }>;
    }

    const first = await create("первый запрос");
    const second = await create("второй запрос");
    return {
      firstIntent: first.id,
      secondIntent: second.id,
      firstIdentity: first.client_identity_id,
      secondIdentity: second.client_identity_id,
    };
  });

  expect(identities.firstIntent).not.toBe(identities.secondIntent);
  expect(identities.firstIdentity).toBeTruthy();
  expect(identities.firstIdentity).toBe(identities.secondIdentity);

  const cookies = await context.cookies();
  const session = cookies.find((cookie) => cookie.name === "__Host-apgic_session");
  expect(session).toBeTruthy();
  expect(session?.httpOnly).toBeTruthy();
  expect(session?.secure).toBeTruthy();
  expect(session?.sameSite).toBe("Lax");
});

test("help intent journey stays usable and accessible", async ({ page }) => {
  await page.goto("/");

  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  const journeyProgress = page.getByRole("navigation", { name: "Этапы записи" });
  await expect(journeyProgress).toBeVisible();
  const currentJourneyStep = journeyProgress.locator('[aria-current="step"]');
  await expect(currentJourneyStep).toBeVisible();
  await expect(currentJourneyStep).toContainText("Запрос");
  const request = page.getByLabel("С чем нужна помощь");
  await request.fill("Мне тревожно перед выступлениями");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();

  await expect(page.getByText("Это предположение по вашим словам, не диагноз")).toBeVisible();
  await expect(page.getByText("Диагноз не поставлен: нет.")).toBeVisible();

  await page.getByRole("checkbox", { name: "Тревога и волнение" }).uncheck();
  await page.getByRole("checkbox", { name: "Сон" }).check();
  await page.getByRole("button", { name: "Подтвердить и показать специалистов" }).click();

  const cards = page.getByRole("heading", { level: 3 });
  await expect(cards).toHaveCount(1);
  await expect(cards.first()).toHaveText("Марина Лебедева");
  await expect(page.getByText("Илья Соколов")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Сбросить поисковый индекс" })).toBeHidden();
  await page.getByText("Проверка каталога и поисковой проекции").click();
  await expect(page.getByText("В проекции: Марина Лебедева.")).toBeVisible();
  await page.getByRole("button", { name: "Сбросить поисковый индекс" }).click();
  await expect(page.getByText("В проекции никого нет.")).toBeVisible();
  await expect(page.getByRole("heading", { level: 3, name: "Марина Лебедева" })).toBeVisible();
  await page.getByRole("button", { name: "Восстановить поиск из каталога" }).click();
  await expect(page.getByText("В проекции: Марина Лебедева.")).toBeVisible();

  await page.getByRole("button", { name: "Выбрать время у Марина Лебедева" }).click();
  const holds = page.getByRole("button", { name: /Удержать слот/ });
  await expect(holds.first()).toBeVisible();
  const count = await holds.count();
  let held = false;
  for (let index = 0; index < count; index += 1) {
    await holds.nth(index).click();
    const success = page.getByRole("heading", { name: "Слот удерживается" });
    const alert = page.locator(".alert");
    await expect(success.or(alert)).toBeVisible();
    if (await success.isVisible()) {
      held = true;
      break;
    }
  }
  expect(held).toBeTruthy();
  await expect(page.getByText(/^Бронь \S+ в состоянии HELD\./)).toBeVisible();
  await expect(page.getByText("APGIC не принимает деньги.")).toBeVisible();
  await page.getByRole("button", { name: "Выбрать Карта через внешнего провайдера" }).click();
  await expect(page.getByRole("heading", { name: "Поручение на оплату создано" })).toBeVisible();
  await expect(page.getByText("APGIC принимает деньги: нет.")).toBeVisible();
  await expect(page.getByText("PENDING_PAYMENT", {exact: true})).toBeVisible();
  await page.getByRole("button", { name: "Зафиксировать подтверждение внешнего провайдера" }).click();
  await expect(page.getByRole("heading", { name: "Бронь подтверждена провайдером" })).toBeVisible();
  await expect(page.locator(".consultation-stage .booking-summary").getByText("CONFIRMED", {exact: true})).toBeVisible();
  await page.getByRole("button", { name: "Зафиксировать подтверждение внешнего провайдера" }).click();
  await expect(page.getByText("Повтор: уже учтён.")).toBeVisible();
  await expect(page.getByText("Служебное уведомление о брони отправлено без маркетингового согласия.")).toBeVisible();
  await expect(page.getByText("Вход откроется за 15 минут до начала.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Завершить без доказательства" })).toBeHidden();
  await page.getByText("Служебные проверки безопасности").click();
  await page.getByRole("button", { name: "Завершить без доказательства" }).click();
  await expect(page.locator(".alert")).toContainText("доказательство провайдера");
  await page.getByRole("button", { name: "Зафиксировать факты входа" }).click();
  await expect(page.getByText("Сессия IN_PROGRESS.")).toBeVisible();
  await page.getByRole("button", { name: "Сообщить о сбое связи" }).click();
  await expect(page.getByText("Сессия RECOVERING.")).toBeVisible();
  await expect(page.getByText("Повторное списание: нет.")).toBeVisible();
  await expect(page.getByText("Сессия COMPLETED.")).toHaveCount(0);
  await page.getByRole("button", { name: "Восстановление удалось" }).click();
  await expect(page.getByText("Сессия IN_PROGRESS.")).toBeVisible();
  await page.getByRole("button", { name: "Завершить по доказательству провайдера" }).click();
  await expect(page.getByText("Сессия COMPLETED.")).toBeVisible();
  await expect(page.getByText("Повторное списание: нет.")).toBeVisible();
  await expect(page.getByText("Сырая запись в деле: нет.")).toBeVisible();
  await page.getByRole("button", { name: "Передать сырую запись в рост" }).click();
  await expect(page.locator(".alert")).toContainText("согласия");
  await page.getByRole("button", { name: "Отменить бронь через внешнего провайдера" }).click();
  await expect(page.getByRole("heading", { name: "Бронь отменена" })).toBeVisible();
  // The booking and financial projections may both legitimately display
  // CANCELLED. Assert the canonical cancellation outcome, not an ambiguous
  // text match across two independent server-owned read models.
  const cancellation = page.locator(".cancellation-result .booking-summary");
  await expect(cancellation.getByText("CANCELLED", {exact: true})).toBeVisible();
  await expect(cancellation.getByText("SUCCEEDED", {exact: true})).toBeVisible();
  await expect(page.getByRole("region", {name: "Результат консультации"})).toHaveCount(0);
  await expect(page.getByText("APGIC возвращает деньги: нет.")).toBeVisible();
  await page.getByRole("button", { name: "Отменить бронь через внешнего провайдера" }).click();
  await expect(page.getByText("Повтор: уже учтён.").last()).toBeVisible();
  await page.getByText("Управление учётной записью").click();
  const canonicalDeletion = page.getByRole("link", { name: "Подать запрос или проверить статус удаления" });
  await expect(canonicalDeletion).toHaveAttribute("href", "/personal");
  await expect(page.getByRole("button", { name: "Удалить учётную запись" })).toHaveCount(0);
  await expect(page.getByText("Подача запроса не означает, что данные уже стёрты.", { exact: false })).toBeVisible();

  const layout = await page.evaluate(() => ({
    viewportWidth: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
    mainWidth: document.querySelector("main")?.getBoundingClientRect().width ?? 0,
  }));
  expect(layout.documentWidth).toBeLessThanOrEqual(layout.viewportWidth + 1);
  expect(layout.mainWidth).toBeGreaterThan(0);
  expect(layout.mainWidth).toBeLessThanOrEqual(layout.viewportWidth + 1);

  const accessibility = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"])
    .analyze();
  expect(accessibility.violations).toEqual([]);
});

test("live client sees reviewed specialists without fabricated prices or booking", async ({ page }) => {
  await page.route("**/v1/help-intents/*/confirm", async (route) => {
    const response = await route.fetch();
    const intent = await response.json();
    await route.fulfill({
      response,
      contentType: "application/json",
      body: JSON.stringify({ ...intent, catalog_mode: "LIVE" }),
    });
  });
  await page.route("**/v1/help-intents/*/matches**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        topic: "sleep",
        catalog_mode: "LIVE",
        matches: [],
        ranking_policy_version: "ranking-v1",
      }),
    });
  });
  const seenSearchTopics = new Set<string>();
  await page.route("**/v1/search?topic=*", async (route) => {
    const topic = new URL(route.request().url()).searchParams.get("topic");
    if (topic) seenSearchTopics.add(topic);
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        topic,
        owns_qualification: false,
        stale: false,
        rebuilt: false,
        notice: "Public discovery only",
        // A verified profile published *only* under the second topic must
        // appear in live discovery; the sleep-only projection is empty.
        entries: topic === "anxiety" ? [{
          specialist_id: "approved-real-profile",
          display_name: "Специалист с проверенной квалификацией",
          topics: ["anxiety"],
        }] : [],
      }),
    });
  });

  await page.goto("/");
  await page.getByLabel("С чем нужна помощь").fill("Проблемы со сном и бессонница");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();
  await page.getByRole("checkbox", { name: "Сон" }).check();
  await page.getByRole("checkbox", { name: "Тревога и волнение" }).check();
  await page.getByRole("button", { name: "Подтвердить и показать специалистов" }).click();

  const discovery = page.getByRole("region", { name: "Опубликованные профили без доступной записи" });
  await expect(discovery).toBeVisible();
  await expect(discovery.getByText("Специалист с проверенной квалификацией")).toBeVisible();
  expect([...seenSearchTopics].sort()).toEqual(["anxiety", "sleep"]);
  await expect(page.getByText("Публикация профиля подтверждена. Это не предложение консультации: цена и расписание пока не опубликованы.")).toBeVisible();
  await expect(discovery.getByText("Запись пока недоступна", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: /Выбрать время у/ })).toHaveCount(0);
  await expect(page.getByRole("button", { name: /Удержать слот/ })).toHaveCount(0);
  await expect(page.getByText(/0\s*₽/)).toHaveCount(0);
});

test("replacing a help request invalidates stale matches even on API failure", async ({ page }) => {
  await page.goto("/");
  const request = page.getByLabel("С чем нужна помощь");
  await request.fill("Мне сложно уснуть, бессонница");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();
  await expect(page.getByRole("checkbox", { name: "Сон" })).toBeChecked();
  await page.getByRole("button", { name: "Подтвердить и показать специалистов" }).click();
  await expect(page.getByRole("heading", { level: 3, name: "Марина Лебедева" })).toBeVisible();

  await page.route("**/v1/help-intents", async (route) => {
    if (route.request().method() === "POST") {
      await route.fulfill({
        status: 503,
        contentType: "application/json",
        body: JSON.stringify({ message_safe: "Временно недоступно" }),
      });
      return;
    }
    await route.continue();
  });

  await request.fill("Новый запрос о карьере");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();
  await expect(page.locator(".journey-alert")).toContainText("Временно недоступно");
  await expect(page.getByRole("heading", { level: 3, name: "Марина Лебедева" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Подтвердить и показать специалистов" })).toHaveCount(0);
  await expect(page.getByRole("navigation", { name: "Этапы записи" }).locator('[aria-current="step"]')).toContainText("Запрос");
});

test("failed replacement slot hold hides previous checkout instead of mixing bookings", async ({ page }) => {
  await page.goto("/");
  await page.getByLabel("С чем нужна помощь").fill("Проблемы со сном, бессонница");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();
  await expect(page.getByRole("checkbox", { name: "Сон" })).toBeChecked();
  await page.getByRole("button", { name: "Подтвердить и показать специалистов" }).click();
  await page.getByRole("button", { name: "Выбрать время у Марина Лебедева" }).click();
  const slotButtons = page.getByRole("button", { name: /Удержать слот/ });
  await expect(slotButtons.first()).toBeVisible();
  let chosenSlot = -1;
  const count = await slotButtons.count();
  for (let index = 0; index < count; index += 1) {
    await slotButtons.nth(index).click();
    const success = page.getByRole("heading", { name: "Слот удерживается" });
    await expect(success.or(page.locator(".journey-alert"))).toBeVisible();
    if (await success.isVisible()) {
      chosenSlot = index;
      break;
    }
  }
  expect(chosenSlot).toBeGreaterThanOrEqual(0);
  await expect(page.getByRole("button", { name: "Выбрать Карта через внешнего провайдера" })).toBeVisible();

  await page.route("**/v1/slot-holds", async (route) => {
    if (route.request().method() === "POST") {
      await route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ message_safe: "Слот недоступен" }) });
      return;
    }
    await route.continue();
  });
  await slotButtons.nth(chosenSlot).click();
  await expect(page.locator(".journey-alert")).toContainText("Слот недоступен");
  await expect(page.getByRole("heading", { name: "Слот удерживается" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Выбрать Карта через внешнего провайдера" })).toHaveCount(0);
});

test("real site never advertises unconfigured payment methods", async ({ page }) => {
  const fixtureHoldID = "00000000-0000-4000-8000-00000000f188";
  await page.route("**/v1/meta", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ conformance_provider_events: false }),
    });
  });
  await page.route("**/v1/slot-holds", async (route) => {
    if (route.request().method() !== "POST") {
      await route.continue();
      return;
    }
    await route.fulfill({
      status: 201,
      contentType: "application/json",
      body: JSON.stringify({
        id: fixtureHoldID,
        booking_id: "00000000-0000-4000-8000-00000000b188",
        state: "ACTIVE",
        booking_state: "HELD",
        expires_at: "2099-01-01T00:00:00Z",
        reason_code: "HELD",
      }),
    });
  });
  await page.route(`**/v1/slot-holds/${fixtureHoldID}/checkout-options`, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ options: [] }),
    });
  });
  await page.goto("/");
  await page.getByLabel("С чем нужна помощь").fill("Бессонница и проблемы со сном");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();
  await expect(page.getByRole("checkbox", { name: "Сон" })).toBeChecked();
  await page.getByRole("button", { name: "Подтвердить и показать специалистов" }).click();
  await page.getByRole("button", { name: "Выбрать время у Марина Лебедева" }).click();
  const slot = page.getByRole("button", { name: /Удержать слот/ }).first();
  await expect(slot).toBeVisible();
  await slot.click();
  await expect(page.getByRole("heading", { name: "Слот удерживается" })).toBeVisible();
  await expect(page.getByText("Онлайн-оплата через внешнего исполнителя пока недоступна.", { exact: false })).toBeVisible();
  await expect(page.getByText("Время временно удерживается, но запись ещё не подтверждена.", { exact: false })).toBeVisible();
  await expect(page.getByText("Завершите оплату до окончания удержания.")).toHaveCount(0);
  await expect(page.getByText("Указанное время удержания прошло.", { exact: false })).toHaveCount(0);
  await expect(page.getByRole("button", { name: /Выбрать Карта через внешнего провайдера/ })).toHaveCount(0);
  await expect(page.getByRole("button", { name: /Выбрать СБП через внешнего провайдера/ })).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Поручение на оплату создано" })).toHaveCount(0);
});

test("critical journey can be completed from the keyboard", async ({ page }) => {
  await page.goto("/");
  const request = page.getByLabel("С чем нужна помощь");
  await request.focus();
  await page.keyboard.type("Не могу спать, бессонница");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Разобрать запрос" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("checkbox", { name: "Сон" })).toBeChecked();
  const confirm = page.getByRole("button", { name: "Подтвердить и показать специалистов" });
  await confirm.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { level: 3, name: "Марина Лебедева" })).toBeVisible();
});

test("critical journey survives 200% text scaling", async ({ page }) => {
  await page.goto("/");
  await page.evaluate(() => {
    document.documentElement.style.fontSize = "200%";
  });

  const request = page.getByLabel("С чем нужна помощь");
  await expect(request).toBeVisible();
  await request.fill("Не могу спать, бессонница");

  const primary = page.getByRole("button", { name: "Разобрать запрос" });
  await expect(primary).toBeVisible();
  await primary.click();
  await expect(page.getByRole("button", { name: "Подтвердить и показать специалистов" })).toBeVisible();

  const layout = await page.evaluate(() => ({
    viewportWidth: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(layout.documentWidth).toBeLessThanOrEqual(layout.viewportWidth + 1);
});


test("critical journey boots when crypto.randomUUID is unavailable", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(globalThis.crypto, "randomUUID", {
      value: undefined,
      configurable: true,
    });
  });
  await page.goto("/");
  await expect(page.getByLabel("С чем нужна помощь")).toBeVisible();
  await expect(page.getByRole("button", { name: "Разобрать запрос" })).toBeVisible();
});



test("registered unverified specialists can be inspected without bypassing booking gate", async ({ page }) => {
  await page.route("**/v1/specialists/registrations*", route => route.fulfill({
    status: 200, contentType: "application/json",
    body: JSON.stringify({ profiles: [
      { id: "unverified-test", display_name: "Маша", profession_code: "PSYCHOLOGIST", verification_status: "UNVERIFIED" }
    ] })
  }));
  await page.route("**/v1/specialists?*", route => route.fulfill({
    status: 200, contentType: "application/json",
    body: JSON.stringify({ profiles: [], has_more: false, topic: "", limit: 10, offset: 0, policy_version: "qualification-v1", sort: "DISPLAY_NAME_ASC" })
  }));
  await page.goto("/specialists");
  const section = page.getByRole("region", { name: "Зарегистрированные специалисты — без подтверждённой квалификации" });
  await expect(section.getByRole("heading", { name: "Маша" })).toBeVisible();
  await section.getByRole("button", { name: "Посмотреть сведения" }).click();
  await expect(section.getByRole("region", { name: "Сведения о регистрации: Маша" })).toContainText("Анкета ещё не опубликована");
  await expect(section.getByRole("link", { name: /Описать запрос/ })).toHaveAttribute("href", "/#start");
  await expect(section.getByRole("link", { name: /записаться|оплатить|выбрать время/i })).toHaveCount(0);
  await section.getByRole("button", { name: "Скрыть сведения" }).click();
  await expect(section.getByRole("region", { name: "Сведения о регистрации: Маша" })).toHaveCount(0);
});

test("specialist registration reports unreachable API without losing the form", async ({ page }) => {
  await page.route("**/v1/specialist/profile/confirmed-owner", async route => {
    if (route.request().method() === "PUT") {
      await route.abort("failed");
      return;
    }
    await route.fulfill({ status: 404, headers:{"X-Specialist-Onboarding-Protocol":"1","X-Specialist-Onboarding-Identity":"22222222-2222-4222-8222-222222222222"}, contentType: "application/json", body: JSON.stringify({
      code: "SPECIALIST_PROFILE_NOT_FOUND", message_safe: "Профиль ещё не создан."
    }) });
  });
  await page.goto("/specialist");
  await page.getByLabel("Имя для публичного профиля").fill("Анна Тестова");
  await page.getByRole("button", { name: "Сохранить профиль" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Данные не подтверждены сервером" })).toBeVisible();
  await expect(page.getByLabel("Имя для публичного профиля")).toHaveValue("Анна Тестова");
  await expect(page.getByRole("region", { name: "Кабинет специалиста" })).toHaveCount(0);
});


test("specialist calendar handles locally grouped entries and refresh races", async ({ page }) => {
  const owner="123e4567-e89b-42d3-a456-426614174010";
  await page.route("**/v1/specialist/schedule-policy", route => route.fulfill({ json: { identity_id:owner, policy:null } }));
  let calls = 0;
  await page.route("**/v1/specialist/workspace?**", async route => {
    calls += 1;
    const call = calls;
    if (call === 1) {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(specialistWorkspaceFixture(route,[],owner)) });
      return;
    }
    if (call === 2) await new Promise(resolve => setTimeout(resolve, 250));
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(specialistWorkspaceFixture(route,call === 2 ? [] : [{
        slot_id: "123e4567-e89b-42d3-a456-426614174012", offer_id:"123e4567-e89b-42d3-a456-426614174011", starts_at: new Date(Date.now() + 3600000).toISOString(), ends_at: new Date(Date.now() + 7200000).toISOString(),
        topic_id: "anxiety", editable: true, bookable: true, availability: "BOOKABLE", slot_created_at: "2026-12-24T09:00:00.123456Z"
      }, {
        slot_id: "123e4567-e89b-42d3-a456-426614174013", offer_id:"123e4567-e89b-42d3-a456-426614174011", starts_at: new Date(Date.now() + 10800000).toISOString(), ends_at: new Date(Date.now() + 14400000).toISOString(),
        topic_id: "anxiety", editable: false, bookable: false, availability: "RESERVED"
      }],owner)) });
  });
  await page.goto("/specialist");
  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" })
    .getByRole("button", { name: "Расписание" }).click();
  const section = page.getByRole("region", { name: "Календарь и записи специалиста" });
  await expect(section.getByText("Редактируемое время (0)")).toBeVisible();
  const delayed = page.waitForResponse(response => response.url().includes("/v1/specialist/workspace?") && response.ok());
  await section.getByRole("button", { name: "Обновить" }).click();
  // Ensure the delayed second response completes before the next refresh.
  await delayed;
  await expect(section.getByText("Редактируемое время (0)")).toBeVisible();
  await expect(section.getByRole("button", { name: "Обновить" })).toBeEnabled();
  await section.getByRole("button", { name: "Обновить" }).click();
  await expect(section.getByText("Редактируемое время (1)")).toBeVisible();
  await expect(section.getByRole("heading", { name: "Доступно для платной записи (1)" })).toBeVisible();
  await expect(section.getByText("Зарезервировано", {exact:false})).toBeVisible();
  await expect(section.getByRole("heading", { name: "Время без записи, недоступное для изменения" })).toBeVisible();
  await expect(section.getByRole("button", { name: "Изменить", exact: true })).toHaveCount(1);
  await expect(section.getByRole("button", { name: "Удалить", exact: true })).toHaveCount(1);
});


test("specialist calendar creates a slot through the canonical offer and reads it back", async ({ page }) => {
  const owner="123e4567-e89b-42d3-a456-426614174010";
  await page.route("**/v1/specialist/schedule-policy", route => route.fulfill({ json: { identity_id:owner, policy:null } }));
  const starts = new Date(Date.now() + 86400000);
  starts.setSeconds(0, 0);
  const ends = new Date(starts.getTime() + 3600000);
  let entries: Array<Record<string, unknown>> = [];
  let writes = 0, legacyWrites = 0;
  await page.route("**/v1/specialist/workspace?**", route => route.fulfill({ json: specialistWorkspaceFixture(route,entries,owner) }));
  await page.route("**/v1/specialist/offers", route => route.fulfill({ json: { offers: [
    { id: "123e4567-e89b-42d3-a456-426614174014", topic_id: "sleep", state: "PAUSED" },
    { id: "123e4567-e89b-42d3-a456-426614174011", topic_id: "anxiety", state: "ACTIVE" }
  ] } }));
  await page.route("**/v1/specialist/offers/123e4567-e89b-42d3-a456-426614174011/slots", async route => {
    if (route.request().method() === "POST") legacyWrites++;
    await route.fulfill({ status: 404, json: { code: "NOT_FOUND" } });
  });
  await page.route("**/v1/specialist/offers/123e4567-e89b-42d3-a456-426614174011/slots/confirmed-owner", async route => {
    expect(route.request().method()).toBe("POST");
    expect(route.request().headers()["x-specialist-schedule-identity"]).toBe(owner);
    const body = route.request().postDataJSON();
    expect(body).toEqual({ expected_policy: null, starts_at: starts.toISOString(), ends_at: ends.toISOString() });
    writes++;
    if (writes === 1) {
      await route.fulfill({ status: 409, json: { code: "SPECIALIST_SLOT_CONFLICT" } });
      return;
    }
    if (writes === 3) {
      await route.fulfill({ status: 409, json: { code: "SPECIALIST_SCHEDULE_STALE" } });
      return;
    }
    entries = [{ slot_id: "123e4567-e89b-42d3-a456-426614174012", offer_id:"123e4567-e89b-42d3-a456-426614174011", starts_at: body.starts_at, ends_at: body.ends_at, slot_created_at: "2026-12-24T09:00:00.123456Z", topic_id: "anxiety", editable: true, bookable: true, availability: "BOOKABLE" }];
    await route.fulfill({ status: 201, json: { id: "123e4567-e89b-42d3-a456-426614174012" } });
  });
  await page.goto("/specialist");
  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Расписание" }).click();
  const section = page.getByRole("region", { name: "Календарь и записи специалиста" });
  await section.getByRole("button", { name: "Добавить свободное время" }).click();
  await expect(section.getByLabel("Услуга")).toHaveValue("123e4567-e89b-42d3-a456-426614174011");
  await expect(section.getByLabel("Услуга").locator("option")).toHaveCount(1);
  const local = (d: Date) => d.toISOString().slice(0,16);
  await section.getByLabel("Начало").fill(local(starts));
  await section.getByLabel("Окончание").fill(local(ends));
  await section.getByRole("button", { name: "Создать", exact: true }).click();
  await expect(section.getByRole("alert")).toContainText("Время пересекается");
  await expect(section.getByLabel("Начало")).toHaveValue(local(starts));
  await section.getByRole("button", { name: "Создать", exact: true }).click();
  await expect(section.getByText("Редактируемое время (1)")).toBeVisible();
  expect(writes).toBe(2);
  expect(legacyWrites).toBe(0);
  // A stale policy is not an ordinary overlap: close the old form and require refresh.
  await section.getByRole("button", { name: "Добавить свободное время" }).click();
  await section.getByLabel("Начало").fill(local(starts));
  await section.getByLabel("Окончание").fill(local(ends));
  await section.getByRole("button", { name: "Создать", exact: true }).click();
  await expect(section.getByRole("alert")).toContainText("Расписание изменилось");
  await expect(section.getByRole("button", { name: "Создать", exact: true })).toHaveCount(0);
  const blockedCreate=section.getByRole("button", { name: "Добавить свободное время" });
  await expect(blockedCreate).toBeDisabled();
  const blockedReason="Расписание не подтверждено. Нажмите «Обновить», чтобы снова открыть изменение свободного времени.";
  await expect(section.getByText(blockedReason,{exact:true})).toBeVisible();
  await expect(blockedCreate).toHaveAccessibleDescription(blockedReason);
  await expect(section.getByLabel("Месяц")).toBeDisabled();
  await expect(section.getByText("Редактируемое время (1)")).toHaveCount(0);
  // Only an explicit fresh owner/policy read admits the next mutation.
  await section.getByRole("button", { name: "Обновить", exact:true }).click();
  await expect(section.getByRole("button", { name: "Добавить свободное время" })).toBeEnabled();
  await expect(section.getByText("Редактируемое время (1)")).toBeVisible();
  await expect(section.getByText(blockedReason,{exact:true})).toHaveCount(0);
  expect(writes).toBe(3);
  expect(legacyWrites).toBe(0);
});

test("specialist public editor proves saved state with canonical reload", async ({ page }) => {
  const profile = {
    id: "11111111-1111-4111-8111-111111111111", identity_id: "22222222-2222-4222-8222-222222222222", display_name: "Анна",
    profession_code: "PSYCHOLOGIST", profile_complete: true, review_state: "PENDING",
    capabilities: [], evidence: [], published_topics: []
  };
  let stored = { headline: "", about: "", experience_years: 0, languages: ["ru"], limitations: [] as string[] };
  let reads = 0,revision="a".repeat(64);
  const snapshot=()=>({identity_id:profile.identity_id,profile_id:profile.id,revision,details:stored});
  await page.route("**/v1/specialist/profile/confirmed-owner", route => route.fulfill({
    status: 200, headers:{"X-Specialist-Onboarding-Protocol":"1","X-Specialist-Onboarding-Identity":profile.identity_id}, contentType: "application/json", body: JSON.stringify(profile)
  }));
  await page.route("**/v1/specialist/public-details/confirmed-owner", async route => {
    if (route.request().method() === "PUT") {
      const payload = route.request().postDataJSON() as {expected:{profile_id:string;revision:string};details:typeof stored};
      expect(route.request().headers()["x-specialist-details-identity"]).toBe(profile.identity_id);
      expect(payload.expected).toEqual({profile_id:profile.id,revision});
      stored = payload.details;revision="b".repeat(64);
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(snapshot()) });
      return;
    }
    reads++;
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(snapshot()) });
  });
  await page.goto("/specialist");
  const specialistNav = page.getByRole("navigation", { name: "Навигация кабинета специалиста" });
  await specialistNav.getByRole("button", { name: "О себе" }).click();
  await page.getByLabel("Короткое профессиональное описание").fill("Работа со стрессом");
  await page.getByLabel("Языки (коды через запятую, например ru, en)").fill("ru, en");
  await page.getByRole("button", { name: "Сохранить описание" }).click();
  await expect(page.getByRole("status").filter({ hasText: "повторно загружено с сервера" })).toBeVisible();
  expect(reads).toBeGreaterThanOrEqual(2);
  await page.reload();
  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" })
    .getByRole("button", { name: "О себе" }).click();
  await expect(page.getByLabel("Короткое профессиональное описание")).toHaveValue("Работа со стрессом");
  await expect(page.getByLabel("Языки (коды через запятую, например ru, en)")).toHaveValue("ru, en");
});

test("specialist onboarding preserves evidence and publish boundaries", async ({ page }) => {
  type Profile = {
    id: string;
    identity_id: string;
    display_name: string;
    profession_code: string;
    profile_complete: boolean;
    review_state: string;
    capabilities: Array<{
      topic_id: string;
      evidence_state: string;
      verification_state: string;
      evidence_refs: string[];
    }>;
    evidence: Array<{
      id: string;
      topic_id: string;
      kind: string;
      reference: string;
      state: string;
      submitted_at: string;
    }>;
    published_topics: string[];
  };

  let profile: Profile | null = null;
  await page.route("**/v1/specialist/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const json = request.postDataJSON?.() as Record<string, string> | undefined;

    if (path === "/v1/specialist/profile/confirmed-owner" && request.method() === "GET") {
      if (!profile) {
        await route.fulfill({ status: 404, headers:{"X-Specialist-Onboarding-Protocol":"1","X-Specialist-Onboarding-Identity":"identity-e2e"}, contentType: "application/json", body: JSON.stringify({
          code: "SPECIALIST_PROFILE_NOT_FOUND",
          message_safe: "Профессиональный профиль ещё не создан.",
          correlation_id: "e2e",
          retryable: false,
        }) });
        return;
      }
      await route.fulfill({ status: 200, headers:{"X-Specialist-Onboarding-Protocol":"1","X-Specialist-Onboarding-Identity":"identity-e2e"}, contentType: "application/json", body: JSON.stringify(profile) });
      return;
    }

    if (path === "/v1/specialist/profile/confirmed-owner" && request.method() === "PUT") {
      profile = {
        id: "specialist-e2e",
        identity_id: "identity-e2e",
        display_name: json?.display_name || "",
        profession_code: json?.profession_code || "",
        profile_complete: true,
        review_state: "PENDING",
        capabilities: [],
        evidence: [],
        published_topics: [],
      };
      await route.fulfill({ status: 200, headers:{"X-Specialist-Onboarding-Protocol":"1","X-Specialist-Onboarding-Identity":"identity-e2e"}, contentType: "application/json", body: JSON.stringify(profile) });
      return;
    }

    if (path === "/v1/specialist/capabilities/confirmed-owner" && request.method() === "POST" && profile) {
      profile.capabilities = [{
        topic_id: json?.topic_id || "anxiety",
        evidence_state: "SELF_DECLARED",
        verification_state: "NOT_APPLICABLE",
        evidence_refs: [],
      }];
      await route.fulfill({ status: 200, headers:{"X-Specialist-Onboarding-Protocol":"1","X-Specialist-Onboarding-Identity":"identity-e2e"}, contentType: "application/json", body: JSON.stringify(profile) });
      return;
    }

    if (path === "/v1/specialist/evidence/confirmed-owner" && request.method() === "POST" && profile) {
      const reference = json?.reference || "";
      profile.review_state = "MANUAL_REVIEW";
      profile.capabilities = [{
        topic_id: json?.topic_id || "anxiety",
        evidence_state: "DOCUMENT_SUPPORTED",
        verification_state: "PENDING",
        evidence_refs: [reference],
      }];
      profile.evidence = [{
        id: "evidence-e2e",
        topic_id: json?.topic_id || "anxiety",
        kind: json?.kind || "DIPLOMA",
        reference,
        state: "SUBMITTED",
        submitted_at: "2026-09-28T20:00:00Z",
      }];
      await route.fulfill({ status: 201, contentType: "application/json", body: JSON.stringify(profile) });
      return;
    }

    if (path === "/v1/specialist/publish/confirmed-owner" && request.method() === "POST") {
      await route.fulfill({ status: 409, contentType: "application/json", body: JSON.stringify({
        allowed: false,
        reason_codes: ["PUBLISH_REVIEW_INCOMPLETE"],
        published_topics: [],
        policy_version: "qualification-v1",
      }) });
      return;
    }

    await route.fulfill({ status: 404, contentType: "application/json", body: "{}" });
  });

  await page.goto("/specialist");
  await expect(page.getByRole("heading", { level: 1, name: "Кабинет специалиста APGIC" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Мой профиль" })).toBeVisible();

  await page.getByLabel("Имя для публичного профиля").fill("Анна Тестова");
  await page.getByLabel("Профессия").selectOption("PSYCHOLOGIST");
  await page.getByRole("button", { name: "Сохранить профиль" }).click();
  await expect(page.getByText(/Профиль сохранён\. В каталоге вы отображаетесь со статусом/)).toBeVisible();
  await expect(page.getByRole("region", { name: "Кабинет специалиста" })).toBeVisible();
  await expect(page.getByRole("link",{name:"Посмотреть публичную карточку"}))
    .toHaveAttribute("href","/specialist/specialist-e2e");
  await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"О себе"}).click();
  await expect(page.getByRole("heading",{name:"Описание публичной анкеты"})).toBeVisible();
  await page.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Профиль"}).click();
  // After registration, the conditional profile summary must not push the
  // editable workspace beneath an overlapping sticky heading.
  const specialistLayout = await page.evaluate(() => {
    const heading = document.getElementById("onboarding-title")!.getBoundingClientRect();
    const form = document.getElementById("specialist-profile")!.getBoundingClientRect();
    return { headingBottom: heading.bottom, formTop: form.top, formWidth: form.width };
  });
  expect(specialistLayout.formTop).toBeGreaterThanOrEqual(specialistLayout.headingBottom);
  expect(specialistLayout.formWidth).toBeGreaterThan(0);

  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Расписание" }).click();
  await expect(page.getByRole("region", { name: "Календарь и записи специалиста" })).toBeVisible();
  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Профиль" }).click();
  await expect(page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Документы" })).toBeVisible();
  await expect(page.getByRole("region", { name: "Кабинет специалиста" }).getByRole("status").filter({ hasText: "Специализация не подтверждена" }).first()).toBeVisible();

  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Направления" }).click();
  await page.getByLabel("Направление", {exact:true}).selectOption("anxiety");
  await page.getByRole("button", { name: "Добавить направление" }).click();
  await expect(page.getByText("SELF_DECLARED · NOT_APPLICABLE")).toBeVisible();

  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Документы" }).click();
  await page.getByLabel("Ссылка или номер подтверждения").fill("document:e2e-diploma");
  await page.getByRole("button", { name: "Передать на проверку" }).click();
  await expect(page.getByText("SUBMITTED · Тревога и стресс")).toBeVisible();
  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Направления" }).click();
  await expect(page.getByText("DOCUMENT_SUPPORTED · PENDING")).toBeVisible();
  await page.getByRole("navigation", { name: "Навигация кабинета специалиста" }).getByRole("button", { name: "Публикация" }).click();
  await expect(page.getByText(/Review профиля:/)).toContainText("MANUAL_REVIEW");

  await page.getByRole("button", { name: "Проверить и опубликовать" }).click();
  await expect(page.getByRole("status").filter({ hasText: "PUBLISH_REVIEW_INCOMPLETE" })).toContainText("PUBLISH_REVIEW_INCOMPLETE");
  await expect(page.getByText(/Опубликовано:/)).toContainText("пока ничего");
  // Every dashboard action opens its existing canonical owner, not a mock UI.
  const dashboardNav=page.getByRole("navigation",{name:"Навигация кабинета специалиста"});
  await dashboardNav.getByRole("button",{name:"Услуги и цены"}).click();
  await expect(page.getByRole("heading",{name:"Услуги и доступное время"})).toBeVisible();
  await dashboardNav.getByRole("button",{name:"Расписание"}).click();
  await expect(page.getByRole("region",{name:"Календарь и записи специалиста"})).toBeVisible();
  await dashboardNav.getByRole("button",{name:"Консультации"}).click();
  await expect(page.getByRole("heading",{name:"Вернуться к своей консультации"})).toBeVisible();
  await dashboardNav.getByRole("button",{name:"Курсы и ученики"}).click();
  await expect(page.getByRole("heading",{name:"Мои курсы и ученики"})).toBeVisible();
  await expect(page.getByRole("link",{name:/Проверить работы/})).toHaveAttribute("href","/academy?tab=reviews");
  await dashboardNav.getByRole("button",{name:"Профиль"}).click();
  await page.getByLabel("Имя для публичного профиля").fill("Черновик имени");
  await expect(page.getByText("Есть несохранённые изменения")).toBeVisible();
  await dashboardNav.getByRole("button",{name:"Документы"}).click();
  await dashboardNav.getByRole("button",{name:"Профиль"}).click();
  await expect(page.getByLabel("Имя для публичного профиля")).toHaveValue("Черновик имени");
  await page.getByLabel("Имя для публичного профиля").fill("Анна Тестова");
  await dashboardNav.getByRole("button",{name:"Публикация"}).click();


  const layout = await page.evaluate(() => ({
    viewportWidth: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(layout.documentWidth).toBeLessThanOrEqual(layout.viewportWidth + 1);

  const accessibility = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"])
    .analyze();
  expect(accessibility.violations).toEqual([]);
});


test("organization workspace uses real organization lifecycle endpoints", async ({ page }) => {
  type Snapshot = {
    id: string;
    name: string;
    status: string;
    directions: Array<{
      id: string;
      organization_id: string;
      name: string;
      direction_type: string;
      status: string;
    }>;
  };
  type Product = {
    id: string;
    name: string;
    status: "DRAFT" | "PUBLISHED";
    owner_type: "ORGANIZATION";
    owner_id: string;
    commercial_owner_ref: string;
    author_refs: string[];
    revenue_beneficiary_ref: string;
    organization_direction_id: string;
    published_at?: string;
  };
  let snapshot: Snapshot | null = null;
  let products: Product[] = [];

  await page.route("**/v1/organizations**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const body = request.postDataJSON?.() as Record<string, string> | undefined;
    const identity="00000000-0000-4000-8000-000000000100";
    const headers={"X-Organization-Identity":identity};
    if(request.method()==="POST")expect(request.headers()["x-organization-identity"]).toBe(identity);

    if (path === "/v1/organizations/workspace-v1" && request.method() === "GET") {
      await route.fulfill({
        status: 200,
        headers,
        contentType: "application/json",
        body: JSON.stringify({ organizations: snapshot ? [snapshot] : [] }),
      });
      return;
    }

    if (path === "/v1/organizations/workspace-v1" && request.method() === "POST") {
      snapshot = { id: "00000000-0000-4000-8000-000000000101", name: body?.name || "", status: "ACTIVE", directions: [] };
      await route.fulfill({ status: 201, headers, contentType: "application/json", body: JSON.stringify(snapshot) });
      return;
    }
    if (path === "/v1/organizations/00000000-0000-4000-8000-000000000101/products/workspace-v1" && request.method() === "GET") {
      await route.fulfill({
        status: 200,
        headers,
        contentType: "application/json",
        body: JSON.stringify({ products }),
      });
      return;
    }
    if (path === "/v1/organizations/00000000-0000-4000-8000-000000000101/products/workspace-v1" && request.method() === "POST" && snapshot) {
      const requestBody = request.postDataJSON() as {
        name: string;
        direction_id: string;
        commercial_owner_ref: string;
        author_refs: string[];
        revenue_beneficiary_ref: string;
      };
      const product: Product = {
        id: "00000000-0000-4000-8000-000000000103",
        name: requestBody.name,
        status: "DRAFT",
        owner_type: "ORGANIZATION",
        owner_id: snapshot.id,
        commercial_owner_ref: requestBody.commercial_owner_ref,
        author_refs: requestBody.author_refs,
        revenue_beneficiary_ref: requestBody.revenue_beneficiary_ref,
        organization_direction_id: requestBody.direction_id,
      };
      products = [product];
      await route.fulfill({ status: 201, headers, contentType: "application/json", body: JSON.stringify(product) });
      return;
    }
    if (
      path === "/v1/organizations/00000000-0000-4000-8000-000000000101/products/00000000-0000-4000-8000-000000000103/publish/workspace-v1" &&
      request.method() === "POST" &&
      products.length
    ) {
      products = [{ ...products[0], status: "PUBLISHED", published_at: "2026-09-29T18:00:00Z" }];
      await route.fulfill({ status: 200, headers, contentType: "application/json", body: JSON.stringify(products[0]) });
      return;
    }
    if (path === "/v1/organizations/00000000-0000-4000-8000-000000000101/directions/workspace-v1" && request.method() === "POST" && snapshot) {
      snapshot.directions.push({
        id: "00000000-0000-4000-8000-000000000102",
        organization_id: snapshot.id,
        name: body?.name || "",
        direction_type: body?.direction_type || "GENERAL",
        status: "ACTIVE",
      });
      await route.fulfill({ status: 201, headers, contentType: "application/json", body: JSON.stringify(snapshot) });
      return;
    }
    if (path === "/v1/organizations/00000000-0000-4000-8000-000000000101/directions/00000000-0000-4000-8000-000000000102/archive/workspace-v1" && request.method() === "POST" && snapshot) {
      snapshot.directions = snapshot.directions.map((direction) =>
        direction.id === "00000000-0000-4000-8000-000000000102" ? { ...direction, status: "ARCHIVED" } : direction
      );
      await route.fulfill({ status: 200, headers, contentType: "application/json", body: JSON.stringify(snapshot) });
      return;
    }
    await route.fulfill({ status: 404, contentType: "application/json", body: JSON.stringify({ message_safe: "Не найдено" }) });
  });

  await page.goto("/organization");
  await expect(page.getByRole("heading", { level: 1, name: /Управляйте организацией/ })).toBeVisible();
  await page.getByLabel("Название организации").fill("Центр развития");
  await page.getByRole("button", { name: "Создать организацию" }).click();
  await expect(page.getByRole("heading", { name: "Центр развития" })).toBeVisible();
  await expect(page.getByRole("status")).toContainText("активный владелец");

  await page.getByLabel("Название направления").fill("Психологическая помощь");
  await page.getByLabel("Тип направления").selectOption("SERVICE");
  await page.getByRole("button", { name: "Добавить направление" }).click();
  const activeDirectionItem = page.locator(".organization-directions li").filter({ hasText: "Психологическая помощь" }).filter({ hasText: "SERVICE · ACTIVE" });
  await expect(activeDirectionItem).toHaveCount(1);
  await expect(activeDirectionItem).toBeVisible();

  await page.getByLabel("Название продукта").fill("Первичная консультация");
  await page.getByLabel("Направление продукта").selectOption("00000000-0000-4000-8000-000000000102");
  await page.getByLabel("Коммерческий владелец").fill("organization/00000000-0000-4000-8000-000000000101");
  await page.getByLabel("Авторы").fill("identity/specialist-e2e");
  await page.getByLabel("Получатель выручки").fill("identity/specialist-e2e");
  await page.getByRole("button", { name: "Создать черновик продукта" }).click();
  await expect(page.getByText("DRAFT · направление 00000000-0000-4000-8000-000000000102")).toBeVisible();
  await expect(page.getByText("Коммерческий владелец: organization/00000000-0000-4000-8000-000000000101")).toBeVisible();
  await expect(page.getByText("Авторы: identity/specialist-e2e")).toBeVisible();
  await expect(page.getByText("Получатель выручки: identity/specialist-e2e")).toBeVisible();

  await page.getByRole("button", { name: "Опубликовать" }).click();
  const publishedProductItem = page.locator(".organization-products li").filter({ hasText: "PUBLISHED · направление 00000000-0000-4000-8000-000000000102" });
  await expect(publishedProductItem).toHaveCount(1);
  await expect(publishedProductItem.locator(".product-published")).toHaveText("Опубликован");
  await expect(page.getByRole("status")).toContainText("опубликован");

  await page.getByRole("button", { name: "Архивировать" }).click();
  await expect(page.getByText("SERVICE · ARCHIVED")).toBeVisible();
  await expect(page.getByRole("status")).toContainText("История сохранена");

  await page.reload();
  await expect(page.getByRole("heading", { name: "Центр развития" })).toBeVisible();
  await expect(page.getByText("SERVICE · ARCHIVED")).toBeVisible();
  const reloadedPublishedProductItem = page.locator(".organization-products li").filter({ hasText: "PUBLISHED · направление 00000000-0000-4000-8000-000000000102" });
  await expect(reloadedPublishedProductItem).toHaveCount(1);
  await expect(reloadedPublishedProductItem.locator(".product-published")).toHaveText("Опубликован");
  await expect(page.getByRole("status")).toContainText("Организации загружены");

  const accessibility = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"])
    .analyze();
  expect(accessibility.violations).toEqual([]);
});


test("canonical web deep-link fallback revalidates before opening resource route", async ({ page }) => {
  const token = "v1.c2VhbGVkLWFlYWQtYmxvYg";
  const canonicalPath = "/specialists/e2e-specialist";
  await page.route("**/v1/mobile/deep-links/resolve?token=*", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        decision: "ALLOW",
        reason_code: "DEEPLINK_ALLOWED",
        canonical_path: canonicalPath,
        canonical_web_fallback: `https://apgic.ru${canonicalPath}`,
        expires_at: "2026-10-01T12:15:00Z",
      }),
    });
  });

  await page.goto(`/l/${token}`);
  await expect(page).toHaveURL(/\/specialists\/e2e-specialist$/);
  await expect(page.getByRole("heading", { name: "Специалист" })).toBeVisible();
  await expect(page.getByRole("status")).toHaveText("Ресурс подтверждён сервером.");
  await expect(page.getByText("Идентификатор: e2e-specialist")).toBeVisible();
  await page.reload();
  await expect(page.getByRole("status")).toHaveText("Ресурс подтверждён сервером.");
});

test("canonical booking route refuses misleading tab token when server denies ownership", async ({ page }) => {
  const token = "v1.c2VhbGVkLWFlYWQtYmxvYg";
  let ownerReads = 0;
  await page.route("**/v1/bookings/booking-1", async (route) => {
    ownerReads += 1;
    await route.fulfill({
      status: 404,
      contentType: "application/json",
      body: JSON.stringify({ code: "NOT_FOUND", message_safe: "Запись не найдена." }),
    });
  });
  await page.goto("/bookings/booking-1");
  await page.evaluate((value) => {
    // A stale or forged tab token cannot override authoritative ownership.
    sessionStorage.setItem("apgic:deeplink:/bookings/booking-1", value);
  }, token);
  await page.reload();
  await expect(page.getByRole("alert").filter({ hasText: "не принадлежит вашему аккаунту" })).toBeVisible();
  await expect(page.getByRole("region", { name: "Результат консультации" })).toHaveCount(0);
  expect(ownerReads).toBeGreaterThan(0);
});

test("mobile forced-update destination is safe and does not invent store availability", async ({ page }) => {
  await page.goto("/update");
  await expect(page.getByRole("heading", { level: 1, name: "Обновите приложение APGIC" })).toBeVisible();
  await expect(page.getByText("Не удаляйте приложение и не повторяйте оплату")).toBeVisible();
  await expect(page.getByText("официальный магазин или канал", { exact: false })).toBeVisible();
  await expect(page.getByRole("link", { name: "Вернуться на сайт" })).toHaveAttribute("href", "/");
});


test("specialist schedule distinguishes provider outage from no availability and retries without invented booking", async ({ page }) => {
  await page.goto("/");
  await page.getByLabel("С чем нужна помощь").fill("Бессонница");
  await page.getByRole("button", { name: "Разобрать запрос" }).click();
  await page.getByRole("button", { name: "Подтвердить и показать специалистов" }).click();
  await expect(page.getByRole("button", { name: "Выбрать время у Марина Лебедева" })).toBeVisible();

  let scenario: "outage" | "empty" | "live" = "outage";
  await page.route("**/v1/specialists/spec-lebedeva/slots**", async (route) => {
    if (scenario === "outage") {
      await route.fulfill({
        status: 503, contentType: "application/json",
        body: JSON.stringify({message_safe: "Временная ошибка расписания"}),
      });
      return;
    }
    if (scenario === "empty") {
      await route.fulfill({
        status: 200, contentType: "application/json",
        body: JSON.stringify({specialist_id: "spec-lebedeva", slots: []}),
      });
      return;
    }
    await route.continue();
  });

  await page.getByRole("button", { name: "Выбрать время у Марина Лебедева" }).click();
  await expect(page.getByRole("alert").filter({hasText: "Не удалось подтвердить свободное время"})).toBeVisible();
  await expect(page.getByRole("button", {name: /Удержать слот/})).toHaveCount(0);
  await expect(page.getByRole("button", {name: "Повторить загрузку расписания"})).toBeVisible();
  scenario = "empty";
  await page.getByRole("button", {name: "Повторить загрузку расписания"}).click();
  await expect(page.getByRole("status").filter({hasText: "Сейчас нет свободных временных слотов"})).toBeVisible();
  await expect(page.getByRole("button", {name: /Удержать слот/})).toHaveCount(0);
  scenario = "live";
  await page.getByRole("button", {name: "Повторить загрузку расписания"}).click();
  await expect(page.getByRole("button", {name: /Удержать слот/}).first()).toBeVisible();
  await expect(page.getByRole("button", {name: "Повторить загрузку расписания"})).toHaveCount(0);
});
