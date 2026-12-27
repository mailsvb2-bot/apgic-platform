import {expect,test} from "@playwright/test";

test("R7 confirmed END returns to canonical avatar start and clears private text",async({page})=>{
 let starts=0;
 let ends=0;
 await page.route("**/v1/personas",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   available:true,admission:{package_required:false,policy_version:"free",available_units:0},personas:[{id:"persona-a",label:"Собеседник",language:"ru-RU",
    supports_text:true,supports_voice:false,supports_video:false}]
  })
 }));
 await page.route("**/v1/avatar-sessions/current",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({session:null})
 }));
 await page.route("**/v1/avatar-sessions",async route=>{
  starts++;
  await route.fulfill({status:201,contentType:"application/json",body:JSON.stringify({
   session:{session_id:"session-"+starts,persona_id:"persona-a",language:"ru-RU",
    state:"ACTIVE",mode:"TEXT",safety_state:"NORMAL"},
   transport:{launch_url:"",mode:"TEXT",expires_at:""}
  })});
 });
 await page.route("**/v1/avatar-sessions/session-*/turns",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   source:"MODEL_GENERATED",reply:"Ответ собеседника"
  })
 }));
 await page.route("**/v1/avatar-sessions/session-*/actions",async route=>{
  const input=route.request().postDataJSON() as {action:string};
  expect(input.action).toBe("END");
  ends++;
  await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({
   session:{session_id:"session-"+starts,persona_id:"persona-a",language:"ru-RU",
    state:"ENDED",mode:"TEXT",safety_state:"NORMAL"},provider_close:"CONFIRMED"
  })});
 });
 await page.goto("/avatar");
 await page.getByRole("button",{name:"Начать разговор"}).click();
 await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toBeVisible();
 await page.getByLabel("Ваше сообщение").fill("Личная фраза");
 await page.getByRole("button",{name:"Отправить ИИ"}).click();
 await expect(page.getByRole("log",{name:"Временная переписка"})).toContainText("Ответ собеседника");
 await page.getByRole("button",{name:"Завершить и очистить разговор"}).click();
 await expect(page.getByRole("button",{name:"Начать разговор"})).toBeEnabled();
 await expect(page.getByRole("log",{name:"Временная переписка"})).toHaveCount(0);
 await expect(page.getByText("Личная фраза")).toHaveCount(0);
 await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toHaveCount(0);
 await page.getByRole("button",{name:"Начать разговор"}).click();
 await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toBeVisible();
 expect(starts).toBe(2);
 expect(ends).toBe(1);
});

test("R7 terminal handoff cannot repeat privileged session actions",async({page})=>{
 await page.route("**/v1/personas",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   available:true,admission:{package_required:false,policy_version:"free",available_units:0},personas:[{id:"persona-a",label:"Собеседник",language:"ru-RU",
    supports_text:true,supports_voice:false,supports_video:false}]
  })
 }));
 await page.route("**/v1/avatar-sessions/current",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   session:{session_id:"session-1",persona_id:"persona-a",language:"ru-RU",
    state:"ACTIVE",mode:"TEXT",safety_state:"NORMAL"}
  })
 }));
 await page.route("**/v1/avatar-sessions/session-1/actions",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   session:{session_id:"session-1",persona_id:"persona-a",language:"ru-RU",
    state:"ENDED",mode:"TEXT",safety_state:"NORMAL"},provider_close:"CONFIRMED"
  })
 }));
 await page.goto("/avatar");
 await page.getByRole("button",{name:"Перейти к человеку и отключить ИИ"}).click();
 await expect(page.getByText("Аватар отключён.")).toBeVisible();
 await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toHaveCount(0);
 await expect(page.getByRole("button",{name:"Перейти к человеку и отключить ИИ"})).toHaveCount(0);
 await expect(page.getByRole("link",{name:"Подобрать живого специалиста независимо от ИИ"})).toHaveAttribute("href","/#start");
});


test("R7 uncertain provider closure does not silently issue a fresh session",async({page})=>{
 await page.route("**/v1/personas",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   available:true,admission:{package_required:false,policy_version:"free",available_units:0},personas:[{id:"persona-a",label:"Собеседник",language:"ru-RU",
    supports_text:true,supports_voice:false,supports_video:false}]
  })
 }));
 await page.route("**/v1/avatar-sessions/current",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   session:{session_id:"session-1",persona_id:"persona-a",language:"ru-RU",
    state:"ACTIVE",mode:"TEXT",safety_state:"NORMAL"}
  })
 }));
 await page.route("**/v1/avatar-sessions/session-1/actions",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   session:{session_id:"session-1",persona_id:"persona-a",language:"ru-RU",
    state:"ENDED",mode:"TEXT",safety_state:"NORMAL"},provider_close:"DELIVERY_UNCERTAIN"
  })
 }));
 await page.goto("/avatar");
 await page.getByRole("button",{name:"Завершить и очистить разговор"}).click();
 await expect(page.getByText("Локальная сессия заблокирована; внешнее удаление ещё не подтверждено.")).toBeVisible();
 await expect(page.getByRole("button",{name:"Начать разговор"})).toHaveCount(0);
 await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toHaveCount(0);
});

test("paid conversation lost acknowledgement retries only its exact attempt",async({page})=>{
 const owner="00000000-0000-0000-0000-000000000311";
 const seen:{key:string;owner:string;body:unknown}[]=[];
 await page.route("**/v1/personas",route=>route.fulfill({json:{available:true,admission:{package_required:true,identity_id:owner,available_units:2,policy_version:"paid-v1"},personas:[{id:"persona-a",label:"Тест",language:"ru",supports_text:true,supports_voice:false,supports_video:false}]}}));
 await page.route("**/v1/avatar-sessions/current",route=>route.fulfill({json:{session:null}}));
 await page.route("**/v1/avatar-sessions",async route=>{
  const h=route.request().headers();seen.push({key:h["idempotency-key"],owner:h["x-persona-package-identity"],body:route.request().postDataJSON()});
  expect(h["x-persona-package-policy"]).toBe("paid-v1");expect(h["x-persona-package-consent"]).toBe("consume-one");
  if(seen.length===1){await route.abort();return}
  await route.fulfill({json:{session:{session_id:"same",persona_id:"persona-a",language:"ru",state:"ACTIVE",mode:"TEXT",safety_state:"NORMAL"},transport:{launch_url:"",mode:"TEXT",expires_at:""}}});
 });
 await page.goto("/avatar");
 await page.getByRole("button",{name:"Начать и использовать 1 ИИ-сессию"}).click();
 const retry=page.getByRole("button",{name:"Проверить начатую сессию"});
 await expect(retry).toBeEnabled();await expect(page.getByLabel("Цель общения")).toBeDisabled();
 await retry.click();await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toBeVisible();
 expect(seen).toHaveLength(2);expect(seen[0]).toEqual(seen[1]);expect(seen[0].owner).toBe(owner);
 await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
 await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toHaveCount(0);
});

test("paid conversation reload waits for owner-bound current readback before start",async({page})=>{
 const owner="00000000-0000-0000-0000-000000000311";let active=false,starts=0;
 const session={session_id:"same",persona_id:"persona-a",language:"ru",state:"ACTIVE",mode:"TEXT",safety_state:"NORMAL"};
 await page.route("**/v1/personas",route=>route.fulfill({json:{available:true,admission:{package_required:true,identity_id:owner,available_units:2,policy_version:"paid-v1"},personas:[{id:"persona-a",label:"Тест",language:"ru",supports_text:true,supports_voice:false,supports_video:false}]}}));
 await page.route("**/v1/avatar-sessions/current",async route=>{
  expect(route.request().headers()["x-persona-package-identity"]).toBe(owner);
  if(active)await new Promise(r=>setTimeout(r,200));
  await route.fulfill({json:{session:active?session:null}});
 });
 await page.route("**/v1/avatar-sessions",async route=>{starts++;active=true;await route.abort()});
 await page.goto("/avatar");
 const start=page.getByRole("button",{name:"Начать и использовать 1 ИИ-сессию"});
 await start.click();await expect(page.getByRole("button",{name:"Проверить начатую сессию"})).toBeEnabled();
 await page.reload();await expect(page.getByRole("button",{name:"Завершить и очистить разговор"})).toBeVisible();
 expect(starts).toBe(1);
});
