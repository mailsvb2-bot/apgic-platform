import { expect, test } from "@playwright/test";

// Personal snapshots and the automatically loaded waitlist share a signed session.
test.beforeEach(async({page})=>{
  await page.route("**/v1/client/waitlist",route=>route.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify({entries:[]}),
  }));
});

// Browser proof is a simulated API contract. Real provider media and PostgreSQL
// ownership are separately verified by R3 domain and integration tests.
test("confirmed booking enables readiness, fail-closed room entry and verified personal outcome", async ({ page, context }) => {
  const id = "00000000-0000-4000-8000-000000000901";
  let ready = false;
  let providerConfigured = false;
  let stableJoinKey: string | null = null;
  let joinRequests = 0;
  let authorityChanged = false;
  let retiredJoinKey: string | null = null;
  let completed = false;
  let outcomeCount = 0;
  const booking = {
    booking_id: id, hold_id: "hold-runtime-e2e", state: "CONFIRMED",
    hold_expires_at: "2026-10-12T10:00:00Z",
    starts_at: "2026-10-12T10:15:00Z", ends_at: "2026-10-12T11:15:00Z",
  };
  await page.route(`**/v1/bookings/${id}`, async route => {
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(booking) });
  });
  // The browser fixture simulates a canonical server-confirmed PSP capture.
  // Production access cannot be inferred from CONFIRMED booking alone.
  await page.route(`**/v1/bookings/${id}/order`, async route => {
    await route.fulfill({status:200, contentType:"application/json", body:JSON.stringify({
      order_id:"order-consultation-e2e", booking_id:id, booking_state:"CONFIRMED",
      payment_state:"CAPTURED", amount_minor:150000, currency:"RUB",
      provider_id:"external-psp", payment_method:"SBP",
    })});
  });
  await page.route(`**/v1/consultations/${id}/ready`, async route => {
    const request = route.request();
    if (request.method() === "POST") {
      expect(request.headers()["x-apgic-request"]).toBe("consultation-v1");
      ready = true;
    }
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({
      booking_id:id, role:"CLIENT", booking_state:"CONFIRMED",
      opens_at:"2026-10-12T10:00:00Z",closes_at:"2026-10-12T11:15:00Z",
      ...(ready ? {client_ready_at:"2026-10-12T10:03:00Z", specialist_ready_at:"2026-10-12T10:04:00Z"} : {}),
    }) });
  });
  await page.route(`**/v1/consultations/${id}/result`, async route => {
    if (!completed) return route.fulfill({status:404,body:"{}"});
    return route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({
      booking_id:id,state:"COMPLETED",provider_instance_id:"communication-1",
      completion_evidence_ref:"provider-signed/complete-1",
    })});
  });
  await page.route(`**/v1/consultations/${id}/join`, async route => {
    const request = route.request();
    expect(request.method()).toBe("POST");
    expect(request.headers()["idempotency-key"]).toMatch(/^consultation-join:/);
    const key = request.headers()["idempotency-key"];
    joinRequests++;
    if (stableJoinKey === null) {expect(key).not.toBe(retiredJoinKey);stableJoinKey = key;}
    else expect(key).toBe(stableJoinKey);
    expect(request.headers()["x-apgic-request"]).toBe("consultation-v1");
    if(authorityChanged){
      authorityChanged=false;retiredJoinKey=stableJoinKey;stableJoinKey=null;
      return route.fulfill({status:403,contentType:"application/json",body:JSON.stringify({code:"COMM_JOIN_AUTHORITY_CHANGED"})});
    }
    await route.fulfill({status:providerConfigured?200:503,contentType:"application/json",
      body:JSON.stringify(providerConfigured?{
        booking_id:id,provider_instance_id:"communication-1",
        join_uri:"https://media.example/room/one?token=ephemeral",
        credential_scope:"ROOM_JOIN",credential_expires_at:"2030-10-12T11:15:00Z",
        reason_code:"COMM_JOIN_ALLOWED",
      }:{error:{code:"COMM_PROVIDER_UNAVAILABLE"}})});
  });
  await page.route(`**/v1/consultations/${id}/outcome`, async route => {
    const request = route.request();
    if (request.method()==="GET") return route.fulfill({status:404,body:"{}"});
    outcomeCount++;
    const body=request.postDataJSON() as {progress:number;match_satisfaction:number;idempotency_key:string};
    expect(body.idempotency_key.length).toBeGreaterThanOrEqual(16);
    await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({
      booking_id:id,progress:body.progress,match_satisfaction:body.match_satisfaction,
      reported_at:"2026-10-12T11:20:00Z",idempotent:false,
    })});
  });
  await page.goto(`/bookings/${id}`);
  const region=page.getByRole("region",{name:"Готовность участников и личный отклик"});
  await expect(region.getByText("Клиент: готовность не подтверждена.",{exact:false})).toBeVisible();
  await expect(region.getByRole("button",{name:"Получить вход в консультацию"})).toHaveCount(0);
  await expect(region.getByRole("heading",{name:"Мой отклик после консультации"})).toHaveCount(0);
  await region.getByRole("button",{name:"Я готов"}).click();
  await expect(region.getByRole("button",{name:"Получить вход в консультацию"})).toBeVisible();
  await region.getByRole("button",{name:"Получить вход в консультацию"}).click();
  await expect(region.getByText(/Вход пока не подтверждён/)).toBeVisible();
  await expect(region.getByRole("button",{name:"Открыть защищённую комнату"})).toHaveCount(0);
  providerConfigured = true;
  await region.getByRole("button",{name:"Получить вход в консультацию"}).click();
  expect(joinRequests).toBe(2);
  const enter = region.getByRole("button",{name:"Открыть защищённую комнату"});
  await expect(enter).toBeVisible();
  await expect(region.locator('a[href*="token=ephemeral"]')).toHaveCount(0);
  let handoffs=0;
  await context.route("https://media.example/room/one?token=ephemeral",route=>{
    handoffs++;expect(route.request().headers().referer).toBeUndefined();
    return route.fulfill({status:200,contentType:"text/html",body:"<html>Isolated media provider</html>"});
  });
  // Revocation/re-grant invalidates the previously issued public key. An
  // explicit retry must use a fresh key; the ambiguous 503 above reused it.
  authorityChanged=true;
  await enter.click();
  await expect(region.getByText(/Вход больше не подтверждён/)).toBeVisible();
  expect(joinRequests).toBe(3);expect(handoffs).toBe(0);
  await region.getByRole("button",{name:"Получить вход в консультацию"}).click();
  await expect(enter).toBeVisible();
  expect(joinRequests).toBe(4);
  const popupPromise=page.waitForEvent('popup');
  await enter.click();
  const popup=await popupPromise;
  await popup.waitForURL(/media\.example\/room\/one/);
  expect(joinRequests).toBe(5);expect(handoffs).toBe(1);
  await popup.close();
  expect(outcomeCount).toBe(0);
  completed = true;
  await page.reload();
  const resumed = page.getByRole("region",{name:"Готовность участников и личный отклик"});
  await expect(resumed.getByRole("heading",{name:"Мой отклик после консультации"})).toBeVisible();
  await resumed.getByLabel("Изменение состояния").selectOption("1");
  await resumed.getByLabel("Насколько подошёл специалист").selectOption("5");
  await resumed.getByRole("button",{name:"Сохранить мой отклик"}).click();
  await expect(resumed.getByText("Ваш отклик сохранён.")).toBeVisible();
  expect(outcomeCount).toBe(1);
  // The completed consultation must lead to the same owner's server-backed
  // personal history, not a browser-local success screen.
  await page.route("**/v1/academy/bank/orders",route=>{
    expect(route.request().method()).toBe("GET");
    return route.fulfill({json:{identity_id:"00000000-0000-4000-8000-000000000902",orders:[]}});
  });
  await page.route("**/v1/client/personal", async route => route.fulfill({
    status: 200, contentType: "application/json",
    body: JSON.stringify({
      identity_id: "00000000-0000-4000-8000-000000000902",
      as_of: "2026-10-12T12:00:00Z",
      preferences: { display_name: "Клиент", locale: "ru", time_zone: "Europe/Moscow" },
      upcoming: [], requests: [],
      history: [{
        booking_id: id, state: "COMPLETED",
        starts_at: "2026-10-12T10:15:00Z", ends_at: "2026-10-12T11:15:00Z",
        specialist_name: "Ирина Тестовая", specialist_profession: "PSYCHOLOGIST",
        consultation_state: "COMPLETED",
      }],
    }),
  }));
  await resumed.getByRole("link", { name: "Посмотреть завершённую консультацию в личном кабинете" }).click();
  await expect(page).toHaveURL(new RegExp("/personal#personal-history$"));
  await expect(page.getByRole("heading", { name: "История встреч" })).toBeVisible();
  await expect(page.getByText("Ирина Тестовая")).toBeVisible();
  await expect(page.getByRole("link", { name: "Детали записи" })).toHaveAttribute("href", `/bookings/${id}`);
});

test("verified historical completion remains reachable when active payment entitlement cannot be established", async ({ page }) => {
  const id = "00000000-0000-4000-8000-000000000911";
  await page.route(`**/v1/bookings/${id}`, route => route.fulfill({
    status: 200, contentType: "application/json",
    body: JSON.stringify({
      booking_id: id, hold_id: "hold-history-e2e", state: "COMPLETED",
      hold_expires_at: "2026-10-12T10:00:00Z",
      starts_at: "2026-10-12T10:15:00Z", ends_at: "2026-10-12T11:15:00Z",
    }),
  }));
  await page.route(`**/v1/bookings/${id}/order`, route => route.fulfill({ status: 503, body: "{}" }));
  await page.route(`**/v1/consultations/${id}/result`, route => route.fulfill({
    status: 200, contentType: "application/json",
    body: JSON.stringify({
      booking_id: id, state: "COMPLETED", provider_instance_id: "communication-1",
      completion_evidence_ref: "provider-signed/finished-911",
    }),
  }));
  await page.route("**/v1/academy/bank/orders",route=>{
    expect(route.request().method()).toBe("GET");
    return route.fulfill({json:{identity_id:"00000000-0000-4000-8000-000000000912",orders:[]}});
  });
  await page.route(`**/v1/client/personal`, route => route.fulfill({
    status: 200, contentType: "application/json",
    body: JSON.stringify({
      identity_id: "00000000-0000-4000-8000-000000000912",
      as_of: "2026-10-12T12:00:00Z",
      preferences: { display_name: "Клиент", locale: "ru", time_zone: "Europe/Moscow" },
      upcoming: [], requests: [],
      history: [{
        booking_id: id, state: "COMPLETED",
        starts_at: "2026-10-12T10:15:00Z", ends_at: "2026-10-12T11:15:00Z",
        specialist_name: "Проверенный специалист", specialist_profession: "PSYCHOLOGIST",
        consultation_state: "COMPLETED",
      }],
    }),
  }));
  await page.goto(`/bookings/${id}`);
  await expect(page.getByText(/Платёжные сведения не удалось проверить/)).toBeVisible();
  await expect(page.getByRole("button", { name: "Я готов" })).toHaveCount(0);
  const result = page.getByRole("region", { name: "Результат консультации" });
  await result.getByRole("button", { name: "Проверить результат консультации" }).click();
  await expect(result.getByText("Консультация завершена по подтверждённому событию провайдера.")).toBeVisible();
  await result.getByRole("link", { name: "Посмотреть консультацию в истории личного кабинета" }).click();
  await expect(page).toHaveURL(new RegExp("/personal#personal-history$"));
  await expect(page.getByText("Проверенный специалист")).toBeVisible();
});


test("prepared consultation grant is revalidated at handoff and revoked access cannot open the media room",async({page,context})=>{
 const id="00000000-0000-4000-8000-000000000921";
 let denied=false,requests=0,handoffs=0,key="";
 await page.route(`**/v1/bookings/${id}`,r=>r.fulfill({json:{booking_id:id,hold_id:"hold-revoked",state:"CONFIRMED",hold_expires_at:"2026-10-12T10:00:00Z",starts_at:"2026-10-12T10:15:00Z",ends_at:"2026-10-12T11:15:00Z"}}));
 await page.route(`**/v1/bookings/${id}/order`,r=>r.fulfill({json:{order_id:"order-revoked",booking_id:id,booking_state:"CONFIRMED",payment_state:"CAPTURED",amount_minor:150000,currency:"RUB",provider_id:"test-provider",payment_method:"SBP"}}));
 await page.route(`**/v1/consultations/${id}/ready`,r=>r.fulfill({json:{booking_id:id,role:"CLIENT",booking_state:"CONFIRMED",opens_at:"2026-10-12T10:00:00Z",closes_at:"2026-10-12T11:15:00Z",client_ready_at:"2026-10-12T10:00:00Z",specialist_ready_at:"2026-10-12T10:00:00Z"}}));
 await page.route(`**/v1/consultations/${id}/result`,r=>r.fulfill({status:404,json:{}}));
 await page.route(`**/v1/consultations/${id}/join`,r=>{
  const candidate=r.request().headers()["idempotency-key"];requests++;
  if(key)expect(candidate).toBe(key);else key=candidate;
  return denied?r.fulfill({status:403,json:{}}):r.fulfill({json:{booking_id:id,provider_instance_id:"provider",join_uri:"https://media.example/revoked?token=synthetic",credential_scope:"ROOM_JOIN",credential_expires_at:"2030-10-12T11:15:00Z",reason_code:"COMM_JOIN_ALLOWED"}});
 });
 await context.route("https://media.example/**",r=>{handoffs++;return r.fulfill({body:"must not open"});});
 await page.goto(`/bookings/${id}`);
 const region=page.getByRole("region",{name:"Готовность участников и личный отклик"});
 await region.getByRole("button",{name:"Получить вход в консультацию"}).click();
 const enter=region.getByRole("button",{name:"Открыть защищённую комнату"});
 await expect(enter).toBeVisible();denied=true;
 await enter.click();
 await expect(region.getByText(/Вход больше не подтверждён/)).toBeVisible();
 await expect(enter).toHaveCount(0);expect(requests).toBe(2);expect(handoffs).toBe(0);
});

test("client report requires explicit ratings and fresh completion, reconciles lost acknowledgement and survives reload",async({page})=>{
 const id="00000000-0000-4000-8000-000000000961";
 let role="CLIENT",prior:{booking_id:string;progress:number;match_satisfaction:number;reported_at:string;idempotent:boolean}|null=null,postCount=0,key="",denyRead=true;
 await page.route(`**/v1/bookings/${id}`,r=>r.fulfill({json:{booking_id:id,hold_id:"hold-feedback",state:"COMPLETED",hold_expires_at:"2026-10-12T10:00:00Z",starts_at:"2026-10-12T10:15:00Z",ends_at:"2026-10-12T11:15:00Z"}}));
 await page.route(`**/v1/bookings/${id}/order`,r=>r.fulfill({status:503,json:{}}));
 await page.route(`**/v1/consultations/${id}/ready`,r=>r.fulfill({json:{booking_id:id,role,booking_state:"COMPLETED",consultation_state:"COMPLETED",opens_at:"2026-10-12T10:00:00Z",closes_at:"2026-10-12T11:15:00Z"}}));
 await page.route(`**/v1/consultations/${id}/result`,r=>r.fulfill({json:{booking_id:id,state:"COMPLETED",provider_instance_id:"provider",completion_evidence_ref:"signed-complete"}}));
 await page.route(`**/v1/consultations/${id}/outcome`,r=>{
  if(r.request().method()==="GET")return denyRead?r.fulfill({status:503,json:{}}):prior?r.fulfill({json:prior}):r.fulfill({status:404,json:{}});
  postCount++;const body=r.request().postDataJSON() as {progress:number;match_satisfaction:number;idempotency_key:string};
  if(postCount===1){key=body.idempotency_key;prior={booking_id:id,progress:body.progress,match_satisfaction:body.match_satisfaction,reported_at:"2026-10-12T11:30:00Z",idempotent:false};return r.fulfill({status:503,json:{}});}
  expect(body.idempotency_key).toBe(key);expect(body.progress).toBe(1);expect(body.match_satisfaction).toBe(4);
  return r.fulfill({json:{...prior!,idempotent:true}});
 });
 await page.goto(`/bookings/${id}`);
 const region=page.getByRole("region",{name:"Готовность участников и личный отклик"});
 const send=region.getByRole("button",{name:"Сохранить мой отклик"});
 await expect(region.getByRole("button",{name:"Получить вход в консультацию"})).toHaveCount(0);
 await expect(region.getByText("Не удалось проверить сохранённые оценки.")).toBeVisible();await expect(send).toHaveCount(0);
 denyRead=false;await region.getByRole("button",{name:"Повторить проверку отклика"}).click();
 await expect(send).toBeDisabled();await region.getByLabel("Изменение состояния").selectOption("1");await expect(send).toBeDisabled();
 await region.getByLabel("Насколько подошёл специалист").selectOption("4");await send.click();
 await expect(region.getByText("Сохранение не подтверждено. Повторите отправку той же оценки.")).toBeVisible();
 await expect(region.getByLabel("Изменение состояния")).toBeDisabled();await expect(region.getByLabel("Насколько подошёл специалист")).toBeDisabled();
 await region.getByRole("button",{name:"Повторить отправку отклика"}).click();
 await expect(region.getByText("Ваш отклик сохранён.")).toBeVisible();expect(postCount).toBe(2);
 await page.reload();await expect(region.getByText(/Последняя оценка: изменение 1; удовлетворённость подбором 4/)).toBeVisible();await expect(send).toHaveCount(0);
 await region.getByRole("button",{name:"Добавить новый отклик"}).click();await region.getByLabel("Изменение состояния").selectOption("-1");await region.getByLabel("Насколько подошёл специалист").selectOption("3");
 role="SPECIALIST";await send.click();await expect(region.getByText("Доступ к завершённой консультации больше не подтверждён.")).toBeVisible();
 await expect(region.getByRole("heading",{name:"Мой отклик после консультации"})).toHaveCount(0);expect(postCount).toBe(2);
});


test("ordinary committed readiness with lost reply reads canonical receipt without repeating POST",async({page})=>{
  const id="00000000-0000-4000-8000-000000000911";
  let posts=0, reads=0, ready=false;
  await page.route(`**/v1/bookings/${id}`,r=>r.fulfill({json:{booking_id:id,hold_id:"hold-ready",state:"CONFIRMED",hold_expires_at:"2026-10-12T10:00:00Z",starts_at:"2026-10-12T10:15:00Z",ends_at:"2026-10-12T11:15:00Z"}}));
  await page.route(`**/v1/bookings/${id}/order`,r=>r.fulfill({json:{order_id:"order-ready",booking_id:id,booking_state:"CONFIRMED",payment_state:"CAPTURED",amount_minor:150000,currency:"RUB",provider_id:"external-psp",payment_method:"SBP"}}));
  await page.route(`**/v1/consultations/${id}/ready`,async r=>{
    if(r.request().method()==="POST"){posts++;ready=true;return r.abort("failed");}
    reads++;return r.fulfill({json:{booking_id:id,role:"CLIENT",booking_state:"CONFIRMED",opens_at:"2026-10-12T10:00:00Z",closes_at:"2026-10-12T11:15:00Z",specialist_ready_at:"2026-10-12T10:01:00Z",...(ready?{client_ready_at:"2026-10-12T10:02:00Z"}:{})}});
  });
  await page.route(`**/v1/consultations/${id}/result`,r=>r.fulfill({status:404,body:"{}"}));
  await page.goto(`/bookings/${id}`);
  const region=page.getByRole("region",{name:"Готовность участников и личный отклик"});
  await expect(region.getByRole("button",{name:"Я готов"})).toBeVisible(); const before=reads;
  await region.getByRole("button",{name:"Я готов"}).click();
  await expect(region.getByText("Готовность обеих сторон подтверждена сервером. Можно запросить вход в комнату.")).toBeVisible();
  await expect(region.getByRole("button",{name:"Получить вход в консультацию"})).toBeVisible();
  expect(posts).toBe(1);expect(reads).toBe(before+1);
});
