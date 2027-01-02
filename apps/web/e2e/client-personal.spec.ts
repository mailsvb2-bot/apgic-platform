import {expect,test} from "@playwright/test";

// Personal snapshots and the automatically loaded waitlist share a signed session.
test.beforeEach(async({page})=>{
  await page.route("**/v1/client/waitlist",route=>route.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify({identity_id:identity,entries:[]}),
  }));
  // The added signed read-only purchase projection is scoped to the same
  // fixture owner. No unsigned fallback or cross-account success is allowed.
  await page.route("**/v1/academy/bank/orders",route=>{
    expect(route.request().method()).toBe("GET");
    return route.fulfill({json:{identity_id:identity,orders:[]}});
  });
});

const booking="123e4567-e89b-42d3-a456-426614174001";
const identity="123e4567-e89b-42d3-a456-426614174000";
const makeView=(more=false)=>({
  identity_id:identity,as_of:"2026-10-12T10:00:00Z",
  preferences:{display_name:"Анна",locale:"ru",time_zone:"Europe/Moscow"},
  upcoming:[{booking_id:booking,state:"CONFIRMED",starts_at:"2026-10-15T14:00:00Z",ends_at:"2026-10-15T15:00:00Z",specialist_name:"Ирина Тестовая",specialist_profession:"PSYCHOLOGIST"}],
  history:more?[{booking_id:"123e4567-e89b-42d3-a456-426614174002",state:"COMPLETED",starts_at:"2026-10-01T12:00:00Z",ends_at:"2026-10-01T13:00:00Z",specialist_name:"Ирина Тестовая",specialist_profession:"PSYCHOLOGIST",consultation_state:"COMPLETED"}]:[{booking_id:"123e4567-e89b-42d3-a456-426614174099",state:"CANCELLED",starts_at:"2026-10-05T12:00:00Z",ends_at:"2026-10-05T13:00:00Z",specialist_name:"Отменённая запись",specialist_profession:"PSYCHOLOGIST"}],
  requests:[{id:"123e4567-e89b-42d3-a456-426614174003",state:"CONFIRMED",topics:["sleep"],created_at:"2026-10-09T12:00:00Z"}],
  ...(!more?{next_history_cursor:"test-cursor"}:{}),
});
test("personal workspace loads owner snapshot, saves preferences and advances history",async({page})=>{
  let saved=false;
  await page.route("**/v1/client/personal/preferences/confirmed-owner",route=>{
    saved=true;
    expect(route.request().headers()["x-client-personal-identity"]).toBe(identity);
    expect(route.request().postDataJSON()).toEqual({expected:{display_name:"Анна",locale:"ru",time_zone:"Europe/Moscow"},preferences:{display_name:"Аня",locale:"ru",time_zone:"Europe/Moscow"}});
    return route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({display_name:"Аня",locale:"ru",time_zone:"Europe/Moscow",updated_at:"2026-10-12T10:00:01.000001Z"})});
  });
  await page.route("**/v1/client/personal**",route=>{
    if(new URL(route.request().url()).pathname!=="/v1/client/personal")return route.fallback();
    const more=new URL(route.request().url()).searchParams.has("history_cursor");
    return route.fulfill({status:200,contentType:"application/json",headers:{"cache-control":"no-store"},body:JSON.stringify(makeView(more))});
  });
  await page.goto("/personal");
  await expect(page.getByRole("heading",{name:"Мой кабинет"})).toBeVisible();
  await expect(page.getByText("Ирина Тестовая").first()).toBeVisible();
  await page.getByRole("button",{name:"Показать более ранние записи"}).click();
  await expect(page.getByText("Завершена").first()).toBeVisible();
  await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Аня");
  await page.getByRole("button",{name:"Сохранить настройки"}).click();
  await expect.poll(()=>saved).toBe(true);
});
test("deletion request status remains accessible when personal history API is unavailable",async({page})=>{
  await page.route("**/v1/client/personal",r=>r.fulfill({
    status:503,contentType:"application/json",body:'{"code":"PERSONAL_UNAVAILABLE"}',
  }));
  await page.route("**/v1/client/account-deletion-requests",r=>r.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify({
      id:"123e4567-e89b-42d3-a456-426614174014",
      state:"REQUESTED",source:"WEB",
      created_at:"2026-10-27T12:00:00Z",updated_at:"2026-10-27T12:00:00Z",
      notice:"Стирание данных ещё не выполнено.",idempotent:false,pending_providers:0,
    }),
  }));
  await page.goto("/personal");
  await expect(page.getByRole("alert").filter({hasText:"Сейчас не удалось получить данные"})).toBeVisible();
  await expect(page.getByRole("heading",{name:"Удаление учётной записи"})).toBeVisible();
  await page.getByRole("button",{name:"Проверить статус запроса"}).click();
  await expect(page.getByRole("status").filter({hasText:"Запрос получен. Подтвердите удаление данных."})).toBeVisible();
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toHaveCount(0);
});

test("personal workspace fails closed without signed session",async({page})=>{
  await page.route("**/v1/client/personal",r=>r.fulfill({status:401,body:'{"code":"CLIENT_SESSION_REQUIRED"}'}));
  await page.goto("/personal");
  await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toContainText("Нет подтверждённой сессии");
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toHaveCount(0);
});

test("anonymous acquisition stays stable and exposes no untrusted account entry",async({page})=>{
  await page.route("**/v1/client/personal",r=>r.fulfill({status:401,body:'{"code":"CLIENT_SESSION_REQUIRED"}'}));
  await page.goto("/");
  await expect(page.getByRole("heading",{level:1})).toBeVisible();
  await expect(page.getByRole("link",{name:"Мой кабинет"})).toHaveCount(0);
});
test("signed client can enter personal workspace from the same public landing page",async({page})=>{
  await page.route("**/v1/client/personal",r=>r.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify(makeView()),
  }));
  await page.goto("/");
  await page.getByRole("link",{name:"Мой кабинет"}).click();
  await expect(page).toHaveURL(/\/personal$/);
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
});

test("expired signed session during history paging clears private records and requires sign-in",async({page})=>{
  await page.route("**/v1/client/personal**",route=>{
    if(new URL(route.request().url()).pathname!=="/v1/client/personal")return route.fallback();
    const cursor=new URL(route.request().url()).searchParams.has("history_cursor");
    return route.fulfill(cursor?
      {status:401,contentType:"application/json",body:'{"code":"CLIENT_SESSION_EXPIRED"}'}:
      {status:200,contentType:"application/json",body:JSON.stringify(makeView())});
  });
  await page.goto("/personal");
  await expect(page.getByText("Ирина Тестовая").first()).toBeVisible();
  await page.getByRole("button",{name:"Показать более ранние записи"}).click();
  await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
  await expect(page.getByText("Ирина Тестовая")).toHaveCount(0);
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toHaveCount(0);
});

test("expired signed session during personal preferences write clears old identity",async({page})=>{
  await page.route("**/v1/client/personal/preferences/confirmed-owner",r=>r.fulfill({
    status:403,contentType:"application/json",body:'{"code":"CLIENT_SESSION_EXPIRED"}',
  }));
  await page.route("**/v1/client/personal",r=>r.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify(makeView()),
  }));
  await page.goto("/personal");
  await expect(page.getByText("Ирина Тестовая").first()).toBeVisible();
  await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Аня");
  await page.getByRole("button",{name:"Сохранить настройки"}).click();
  await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
  await expect(page.getByText("Ирина Тестовая")).toHaveCount(0);
  await expect(page.getByRole("heading",{name:"Персональные настройки"})).toHaveCount(0);
});

test("expired signed session during a check-in also erases the old client history",async({page})=>{
  await page.route("**/v1/client/personal/check-ins/confirmed-owner",r=>r.fulfill({
    status:401,contentType:"application/json",body:'{"code":"CLIENT_SESSION_EXPIRED"}',
  }));
  await page.route("**/v1/client/personal**",r=>{
    if(new URL(r.request().url()).pathname!=="/v1/client/personal")return r.fallback();
    return r.fulfill({status:200,contentType:"application/json",body:JSON.stringify(makeView(true))});
  });
  await page.goto("/personal");
  await expect(page.getByText("Ирина Тестовая").first()).toBeVisible();
  await page.getByRole("button",{name:"Сохранить оценку"}).click();
  await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
  await expect(page.getByText("Ирина Тестовая")).toHaveCount(0);
});

test("personal workspace submits persistent deletion request and never claims completed erasure",async({page})=>{
  let requestRecorded=false;
  await page.route("**/v1/client/personal",route=>route.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify(makeView()),
  }));
  await page.route("**/v1/client/account-deletion-requests",route=>{
    if(route.request().method()==="GET"){
      return route.fulfill(requestRecorded
        ?{status:200,contentType:"application/json",body:JSON.stringify({
          id:"123e4567-e89b-42d3-a456-426614174014",state:"REQUESTED",source:"WEB",
          created_at:"2026-10-27T12:00:00Z",updated_at:"2026-10-27T12:00:00Z",
          notice:"Стирание данных ещё не выполнено.",idempotent:false,
        })}
        :{status:404,contentType:"application/json",body:'{"code":"DELETION_REQUEST_NOT_FOUND"}'});
    }
    const body=route.request().postDataJSON();
    expect(body).toEqual({source:"WEB"});
    requestRecorded=true;
    return route.fulfill({status:202,contentType:"application/json",body:JSON.stringify({
      id:"123e4567-e89b-42d3-a456-426614174014",state:"REQUESTED",source:"WEB",
      created_at:"2026-10-27T12:00:00Z",updated_at:"2026-10-27T12:00:00Z",
      notice:"Стирание данных ещё не выполнено.",idempotent:false,
    })});
  });
  await page.goto("/personal");
  await expect(page.getByRole("heading",{name:"Удаление учётной записи"})).toBeVisible();
  const submit=page.getByRole("button",{name:"Подать запрос на удаление аккаунта"});
  await expect(submit).toBeDisabled();
  await page.getByRole("checkbox",{name:/понимаю/i}).check();
  await submit.click();
  await expect(page.getByRole("status").filter({hasText:"Запрос получен. Подтвердите удаление данных."})).toBeVisible();
  await expect(page.getByText("Стирание данных ещё не выполнено.")).toBeVisible();
  await page.reload();
  await page.getByRole("button",{name:"Проверить статус запроса"}).click();
  await expect(page.getByRole("status").filter({hasText:"Запрос получен. Подтвердите удаление данных."})).toBeVisible();
  await expect(page.getByRole("button",{name:"Подать запрос на удаление аккаунта"})).toHaveCount(0);
});

test("R5 verified deletion confirmation follows real user action, never silently hides cabinet",async({page})=>{
  const deletion=(state:string)=>({
    id:"123e4567-e89b-42d3-a456-426614174014",
    state,source:"WEB",created_at:"2026-10-27T12:00:00Z",
    updated_at:"2026-10-27T12:00:00Z",
    notice:state==="REQUESTED"?"Удаление ещё не выполнено.":"Подтверждение принято. Удаление ещё не выполнено.",
    idempotent:false,
  });
  let confirmed=false;
  await page.route("**/v1/client/personal",r=>r.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify(makeView()),
  }));
  await page.route("**/v1/client/account-deletion-requests**",route=>{
    const req=route.request();
    const pathname=new URL(req.url()).pathname;
    if(pathname.endsWith("/confirm")){
      expect(req.headers()["x-apgic-deletion-confirmation"]).toBe("explicit-session-v1");
      expect(req.postDataJSON()).toEqual({confirm:true});
      confirmed=true;
      return route.fulfill({status:202,contentType:"application/json",body:JSON.stringify(deletion("IDENTITY_RECONFIRMED"))});
    }
    if(pathname.endsWith("/account-deletion-requests")&&req.method()==="GET"){
      return route.fulfill({status:200,contentType:"application/json",
        body:JSON.stringify(deletion(confirmed?"IDENTITY_RECONFIRMED":"REQUESTED"))});
    }
    return route.fulfill({status:404});
  });
  await page.goto("/personal");
  await expect(page.getByText("Ирина Тестовая").first()).toBeVisible();
  await page.getByRole("button",{name:"Проверить статус запроса"}).click();
  await expect(page.getByRole("status").filter({hasText:"Запрос получен. Подтвердите удаление данных."})).toBeVisible();
  await page.getByRole("checkbox",{name:/подтверждаю удаление/i}).check();
  await page.getByRole("button",{name:"Подтвердить удаление"}).click();
  await expect(page.getByRole("status").filter({hasText:"Личность подтверждена. Ожидается проверка правил хранения."})).toBeVisible();
  await expect(page.getByText("Ирина Тестовая").first()).toBeVisible();
  await expect(page.getByText("Подтверждение принято. Удаление ещё не выполнено.")).toBeVisible();
});


test("R5 web retains optional possession-factor deletion confirmation from legacy branch",async({page})=>{
  const deletion=(state:string)=>({
    id:"123e4567-e89b-42d3-a456-426614174014",state,source:"WEB",
    created_at:"2026-10-27T12:00:00Z",updated_at:"2026-10-27T12:00:00Z",
    notice:"Стирание ещё не выполнено.",idempotent:false,pending_providers:0,
  });
  let confirmed=false;
  let verified=false;
  await page.route("**/v1/client/personal",r=>r.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify(makeView()),
  }));
  await page.route("**/v1/client/account-deletion-requests**",route=>{
    const req=route.request();
    const url=new URL(req.url()).pathname;
    if(url.endsWith("/factor/enroll")){
      expect(req.method()).toBe("POST");
      expect(req.headers()["x-apgic-deletion-factor"]).toBe("enroll-v1");
      expect(req.postDataJSON()).toEqual({acknowledge:true});
      return route.fulfill({status:201,contentType:"application/json",body:JSON.stringify({
        enrolled:true,ready_at:"2026-10-28T12:00:00Z",secret_base32:"JBSWY3DPEHPK3PXP",
      })});
    }
    if(url.endsWith("/factor/verify")){
      expect(req.method()).toBe("POST");
      expect(req.headers()["x-apgic-deletion-factor"]).toBe("verify-v1");
      expect(req.postDataJSON()).toEqual({code:"123456"});
      verified=true;
      return route.fulfill({status:204});
    }
    if(url.endsWith("/factor")){
      return route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({enrolled:false})});
    }
    if(url.endsWith("/reconfirm")){
      expect(verified).toBe(true);
      expect(req.headers()["x-apgic-deletion-confirmation"]).toBe("verified-step-up-v1");
      expect(req.postDataJSON()).toEqual({confirm:true});
      confirmed=true;
      return route.fulfill({status:200,contentType:"application/json",
        body:JSON.stringify(deletion("IDENTITY_RECONFIRMED"))});
    }
    if(url.endsWith("/account-deletion-requests")&&req.method()==="GET"){
      return route.fulfill({status:200,contentType:"application/json",
        body:JSON.stringify(deletion(confirmed?"IDENTITY_RECONFIRMED":"REQUESTED"))});
    }
    return route.fulfill({status:404});
  });
  await page.goto("/personal");
  await page.getByRole("button",{name:"Проверить статус запроса"}).click();
  await expect(page.getByText("Дополнительное подтверждение через приложение кодов")).toBeVisible();
  await page.getByRole("button",{name:"Проверить готовность приложения кодов"}).click();
  await page.getByRole("button",{name:"Подключить приложение кодов"}).click();
  await expect(page.getByText("JBSWY3DPEHPK3PXP")).toBeVisible();
  await page.getByRole("textbox",{name:"Одноразовый код удаления"}).fill("123456");
  await page.getByRole("button",{name:"Проверить код удаления"}).click();
  await expect(page.getByText("JBSWY3DPEHPK3PXP")).toHaveCount(0);
  await page.getByRole("button",{name:"Подтвердить через приложение кодов"}).click();
  await expect(page.getByRole("status").filter({
    hasText:"Личность подтверждена. Ожидается проверка правил хранения.",
  })).toBeVisible();
  await expect(page.getByRole("button",{name:"Подтвердить через приложение кодов"})).toHaveCount(0);
});
test("expired session during automatic waitlist read clears private personal records",async({page})=>{
  await page.route("**/v1/client/personal",route=>route.fulfill({
    status:200,contentType:"application/json",body:JSON.stringify(makeView()),
  }));
  await page.route("**/v1/client/waitlist",route=>route.fulfill({
    status:401,contentType:"application/json",body:'{"code":"CLIENT_SESSION_EXPIRED"}',
  }));
  await page.goto("/personal");
  await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
  await expect(page.getByText("Ирина Тестовая")).toHaveCount(0);
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toHaveCount(0);
});

for(const outcome of ["confirmed","stale-booking","changed-order","changed-amount","refund","session-expired","late-after-session-loss"] as const){
  test(`earlier consultation verifies existing payment before navigation: ${outcome}`,async({page})=>{
    const oldStart=new Date(Date.now()+72*3600000).toISOString();
    const oldEnd=new Date(Date.parse(oldStart)+3600000).toISOString();
    const newStart=new Date(Date.now()+48*3600000).toISOString();
    const newEnd=new Date(Date.parse(newStart)+3600000).toISOString();
    const wait="123e4567-e89b-42d3-a456-426614174015";
    const slot="123e4567-e89b-42d3-a456-426614174016-slot-"+newStart.slice(0,16).replace(/[-:]/g,"")+"Z";
    const original={booking_id:booking,hold_id:"old-hold",state:"CONFIRMED",starts_at:oldStart,ends_at:oldEnd,hold_expires_at:oldStart};
    const changed={...original,hold_id:"new-hold",starts_at:newStart,ends_at:newEnd};
    const paid={order_id:"same-order",booking_id:booking,booking_state:"CONFIRMED",payment_state:"CAPTURED",amount_minor:190000,currency:"RUB",provider_id:"test-provider",payment_method:"SBP"};
    let posted=0,reads:string[]=[],late:()=>void=()=>{},joined=outcome!=="confirmed";
    const json=(value:unknown,status=200)=>({status,contentType:"application/json",body:JSON.stringify(value)});
    await page.route("**/v1/client/personal",route=>route.fulfill(json({...makeView(),upcoming:[{...makeView().upcoming[0],starts_at:oldStart,ends_at:oldEnd}]})));
    const entry={request:{id:wait,mode:"EARLIER",before:oldStart,booking_id:booking},candidates:[{slot:{id:slot,starts_at:newStart},price_minor:190000,currency:"RUB",display_name:"Ирина Тестовая"}]};
    await page.route("**/v1/client/waitlist",route=>{
      if(route.request().method()==="POST"){
        expect(route.request().postDataJSON()).toEqual({mode:"EARLIER",booking_id:booking,before:oldStart});expect(route.request().headers()["x-waitlist-identity"]).toBe(identity);joined=true;
        return route.fulfill(json(entry.request,201));
      }
      return route.fulfill(json({identity_id:identity,entries:joined?[entry]:[]}));
    });
    // This scenario owns a future appointment, so the participant snapshot
    // must use the same signed synthetic booking as the personal endpoint.
    // Leaving it unmocked reaches the anonymous local API and correctly
    // revokes the private workspace rather than exercising the transfer.
    await page.route(`**/v1/bookings/${booking}/reschedule-requests`,route=>{
      expect(route.request().method()).toBe("GET");
      const current=posted&&outcome!=="stale-booking"?changed:original;
      return route.fulfill(json({booking:{booking_id:booking,state:current.state,starts_at:current.starts_at,ends_at:current.ends_at},requests:[]}));
    });
    await page.route(`**/v1/bookings/${booking}`,route=>{
      reads.push("booking");
      return route.fulfill(json(posted&&outcome!=="stale-booking"?changed:original));
    });
    await page.route(`**/v1/bookings/${booking}/order`,async route=>{
      reads.push("order");
      if(posted&&(outcome==="late-after-session-loss"||outcome==="confirmed"))await new Promise<void>(resolve=>{late=resolve;});
      if(posted&&outcome==="session-expired")return route.fulfill(json({},403));
      const value=posted?(outcome==="changed-order"?{...paid,order_id:"replacement"}:outcome==="changed-amount"?{...paid,amount_minor:1}:outcome==="refund"?{...paid,refund_state:"REQUESTED"}:paid):paid;
      return route.fulfill(json(value));
    });
    await page.route(`**/v1/client/waitlist/${wait}/reschedule`,route=>{
      expect(route.request().method()).toBe("POST");expect(route.request().postDataJSON()).toEqual({slot_id:slot});
      reads.push("transfer");posted++;return route.fulfill(json(changed));
    });
    await page.route("**/v1/client/personal/preferences/confirmed-owner",r=>r.fulfill(json({},401)));
    // Any new checkout would violate the paid transfer contract.
    let checkout=0;await page.route("**/v1/**/checkout*",r=>{checkout++;return r.fulfill(json({},500));});
    if(outcome==="confirmed")await page.clock.install();
    await page.goto("/personal");
    if(outcome==="confirmed"){
      // Unsaved unrelated preferences must survive automatic calendar updates.
      await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Черновик");
      await page.getByRole("button",{name:"Найти более раннюю консультацию"}).click();
      await expect(page.getByText("Без повторной оплаты")).toBeVisible();
    }
    await page.getByRole("button",{name:/^Перенести запись:/}).click();
    if(outcome==="confirmed"){
      // The paid transfer already committed, but its final order readback is
      // deliberately suspended. The calendar poll observes the new start in
      // the meantime and must not tear down the pending verification.
      await expect.poll(()=>reads.length).toBe(5);
      await page.clock.fastForward(61000);
      await expect(page.locator('time[datetime="'+newStart+'"]')).toBeVisible();
      await expect(page.getByRole("textbox",{name:"Как к вам обращаться"})).toHaveValue("Черновик");
      await expect(page.getByRole("button",{name:/^Перенести запись:/})).toBeDisabled();
      expect(posted).toBe(1);late();
      await expect(page).toHaveURL(new RegExp(`/bookings/${booking}$`));
      await expect(page.getByText("Запись подтверждена").first()).toBeVisible();
      expect(reads.slice(0,5)).toEqual(["booking","order","transfer","booking","order"]);
    }else if(outcome==="late-after-session-loss"){
      await expect.poll(()=>reads.length).toBe(5);
      await page.getByRole("button",{name:"Сохранить настройки"}).click();
      await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
      const completed=page.waitForResponse(r=>r.url().endsWith(`/v1/bookings/${booking}/order`)&&r.status()===200);
      late();await completed;await expect(page).toHaveURL(/\/personal$/);
      await expect(page.getByRole("heading",{name:"Лист ожидания"})).toHaveCount(0);
    }else if(outcome==="session-expired"){
      await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
      await expect(page.getByRole("heading",{name:"Лист ожидания"})).toHaveCount(0);
      await expect(page).toHaveURL(/\/personal$/);
    }else{
      await expect(page.getByRole("alert").filter({hasText:"Операция не подтверждена"})).toBeVisible();
      await expect(page).toHaveURL(/\/personal$/);
      await expect(page.getByRole("button",{name:/^Перенести запись:/})).toHaveCount(0);
    }
    expect(posted).toBe(1);expect(checkout).toBe(0);
  });
}

for(const outcome of ["confirmed","wrong-receipt","wrong-readback","lost-reply"] as const){
 test(`specific waitlist reservation requires exact signed readback: ${outcome}`,async({page})=>{
  const wait="123e4567-e89b-42d3-a456-426614174113";
  const slot="123e4567-e89b-42d3-a456-426614174114-slot-20300101T1000Z";
  const until=new Date(Date.now()+86400000).toISOString();
  const starts=new Date(Date.now()+3600000).toISOString();
  const expiry=new Date(Date.now()+900000).toISOString();
  const request={id:wait,mode:"SPECIFIC",before:until};
  const candidate={request,status:"AVAILABLE",specialist_name:"Проверенный специалист ожидания",candidates:[{slot:{id:slot,starts_at:starts},price_minor:190000,currency:"RUB",display_name:"Проверенный специалист ожидания"}]};
  const held={id:"exact-held",booking_id:booking,booking_state:"CONFIRMED",slot_id:slot,expires_at:expiry};
  let stored=false,posted=0,reads=0,bookingReads=0;
  const json=(value:unknown,status=200)=>({status,contentType:"application/json",body:JSON.stringify(value)});
  await page.route("**/v1/client/personal",route=>route.fulfill(json(makeView())));
  await page.route("**/v1/client/waitlist",route=>{
   reads++;
   return route.fulfill(json({identity_id:identity,entries:stored?[{request,status:"RESERVED",specialist_name:candidate.specialist_name,candidates:[],hold:outcome==="wrong-readback"?{...held,id:"other-hold"}:held}]:[candidate]}));
  });
  await page.route(`**/v1/client/waitlist/${wait}/accept`,route=>{
   posted++;
   expect(route.request().postDataJSON()).toEqual({slot_id:slot});
   stored=true;
   if(outcome==="lost-reply")return route.abort("connectionreset");
   return route.fulfill(json(outcome==="wrong-receipt"?{...held,slot_id:"foreign"}:held,201));
  });
  await page.route(`**/v1/bookings/${booking}`,route=>{bookingReads++;return route.fulfill(json({booking_id:booking,hold_id:held.id,state:"CONFIRMED",starts_at:starts,ends_at:new Date(Date.parse(starts)+3000000).toISOString(),hold_expires_at:expiry}));});
  await page.route(`**/v1/bookings/${booking}/order`,route=>route.fulfill(json({order_id:"same-order",booking_id:booking,booking_state:"CONFIRMED",payment_state:"CAPTURED",amount_minor:190000,currency:"RUB",provider_id:"test-provider",payment_method:"BANK_CARD"})));
  let checkout=0;await page.route("**/v1/**/checkout*",route=>{checkout++;return route.fulfill(json({},500));});
  await page.goto("/personal");
  await expect(page.getByRole("heading",{name:candidate.specialist_name})).toBeVisible();
  await page.getByRole("button",{name:"Принять время"}).click();
  if(outcome==="confirmed"){
   await expect(page).toHaveURL(new RegExp(`/bookings/${booking}$`));
   expect(reads).toBeGreaterThanOrEqual(2);
   expect(bookingReads).toBeGreaterThan(0);
  }else{
   await expect(page.getByRole("alert").filter({hasText:"Операция не подтверждена"})).toBeVisible();
   await expect(page).toHaveURL(/\/personal$/);
   expect(bookingReads).toBe(0);
   if(outcome==="lost-reply"){
    await page.getByRole("button",{name:"Проверить лист ожидания"}).click();
    const card=page.getByRole("article").filter({has:page.getByRole("heading",{name:candidate.specialist_name})});
    await expect(card.getByText("Резервирование: CONFIRMED")).toBeVisible();
    await expect(card.getByRole("button",{name:"Убрать из листа ожидания (запись сохраняется)"})).toBeVisible();
    await card.getByRole("button",{name:"Открыть запись"}).click();
    await expect(page).toHaveURL(new RegExp(`/bookings/${booking}$`));
   }
  }
  expect(posted).toBe(1);
  expect(checkout).toBe(0);
 });
}

for(const code of [401,404,503] as const) {
 test(`participant snapshot denial is scoped correctly: ${code}`,async({page})=>{
  const starts=new Date(Date.now()+72*3600000).toISOString(),ends=new Date(Date.parse(starts)+3600000).toISOString();
  let snapshotReads=0;
  await page.route("**/v1/client/personal",r=>{return r.fulfill({json:{...makeView(),upcoming:[{...makeView().upcoming[0],starts_at:starts,ends_at:ends}]}});});
  await page.route(`**/v1/bookings/${booking}/reschedule-requests`,r=>{snapshotReads++;return r.fulfill({status:code,json:{}});});
  await page.clock.install();await page.goto("/personal");
  if(code===401){
   await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
   await expect(page.getByText("Ирина Тестовая")).toHaveCount(0);return;
  }
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  await expect.poll(()=>snapshotReads).toBeGreaterThan(0);
  await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Черновик");
  await page.getByRole("button",{name:"Перенести консультацию / предложения"}).click();
  if(code===404){
   await expect.poll(()=>snapshotReads).toBeGreaterThan(1);
   await expect(page.getByRole("button",{name:"Предложить перенос"})).toHaveCount(0);
   await expect(page.getByRole("status").filter({hasText:"Запись больше недоступна"})).toBeVisible();
  }else await expect(page.getByRole("button",{name:"Предложить перенос"})).toBeDisabled();
  await page.clock.fastForward(61000);
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  // The actual user-visible draft proves no full workspace remount. Shell
  // account-entry discovery may independently refresh its own signed view.
  await expect(page.getByRole("textbox",{name:"Как к вам обращаться"})).toHaveValue("Черновик");
 });
}

for(const outcome of ["different-account","session-revoked","authority-unavailable","late-after-session-loss"] as const){
 test(`scoped 404 revalidates the signed personal owner: ${outcome}`,async({page})=>{
  const starts=new Date(Date.now()+72*3600000).toISOString(),ends=new Date(Date.parse(starts)+3600000).toISOString();
  let denied=false,release!:()=>void,started=false;
  await page.route("**/v1/client/personal",async r=>{
   const original={...makeView(),upcoming:[{...makeView().upcoming[0],starts_at:starts,ends_at:ends}]};
   if(!denied)return r.fulfill({json:original});
   started=true;
   if(outcome==="late-after-session-loss"){await new Promise<void>(resolve=>{release=resolve;});return r.fulfill({json:original});}
   if(outcome==="session-revoked")return r.fulfill({status:401,json:{}});
   if(outcome==="authority-unavailable")return r.fulfill({status:503,json:{}});
   return r.fulfill({json:{...original,identity_id:"123e4567-e89b-42d3-a456-426614174099",preferences:{...original.preferences,display_name:"Чужой аккаунт"},upcoming:[]}});
  });
  await page.route(`**/v1/bookings/${booking}/reschedule-requests`,r=>{
   expect(r.request().method()).toBe("GET");
   return r.fulfill(denied?{status:404,json:{}}:{json:{booking:{booking_id:booking,state:"CONFIRMED",starts_at:starts,ends_at:ends},requests:[]}});
  });
  await page.route("**/v1/client/personal/preferences/confirmed-owner",r=>r.fulfill({status:401,json:{}}));
  await page.goto("/personal");await expect(page.getByText("Ирина Тестовая").first()).toBeVisible();
  await page.getByRole("button",{name:"Перенести консультацию / предложения"}).click();
  // The blank date is deliberately not a valid proposal. Begin a real
  // minute-precise edit against the confirmed current appointment, then
  // exercise scoped owner revalidation with an outstanding draft.
  const input=page.getByLabel("Новая дата и время");
  const submit=page.getByRole("button",{name:"Предложить перенос"});
  await expect(input).toBeEnabled();
  await expect(submit).toBeDisabled();
  const draft=new Date(Date.parse(starts)+60000);
  draft.setUTCSeconds(0,0);
  const local=new Date(draft.getTime()-draft.getTimezoneOffset()*60000).toISOString().slice(0,16);
  await input.fill(local);
  await expect(submit).toBeEnabled();
  denied=true;await page.getByRole("button",{name:"Обновить предложения"}).click();
  await expect.poll(()=>started).toBe(true);
  if(outcome==="late-after-session-loss"){
   await page.getByRole("button",{name:"Сохранить настройки"}).click();
   await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
   const lateResponse=page.waitForResponse(r=>new URL(r.url()).pathname==="/v1/client/personal"&&r.status()===200);
   release();await lateResponse;
  }
  if(outcome==="authority-unavailable")await expect(page.getByRole("alert").filter({hasText:"Не удалось подтвердить актуальный личный кабинет"})).toBeVisible();
  else await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
  await expect(page.getByText("Ирина Тестовая")).toHaveCount(0);
  await expect(page.getByText("Чужой аккаунт")).toHaveCount(0);
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toHaveCount(0);
  await expect(input).toHaveCount(0);
 });
}

test("keyboard waitlist actions identify the exact request and preserve intentional focus",async({page})=>{
 const until=new Date(Date.now()+86400000).toISOString();
 const entries=[
  {request:{id:"wait-one",mode:"SPECIFIC",before:until},specialist_name:"Первый специалист",candidates:[]},
  {request:{id:"wait-two",mode:"SPECIFIC",before:until},specialist_name:"Второй специалист",candidates:[]},
 ];
 let release:()=>void=()=>{},removed:string[]=[],received=0;
 await page.route("**/v1/client/personal",r=>r.fulfill({json:{...makeView(),upcoming:[]}}));
 await page.route("**/v1/client/waitlist",r=>r.fulfill({json:{identity_id:identity,entries:entries.filter(e=>!removed.includes(e.request.id))}}));
 await page.route("**/v1/client/waitlist/*",async r=>{
  expect(r.request().method()).toBe("DELETE");
  const id=r.request().url().split("/").at(-1)!;
  await new Promise<void>(resolve=>{release=resolve;received++;});
  removed.push(id);await r.fulfill({status:204});
 });
 await page.goto("/personal");
 const first=page.getByRole("button",{name:/^Прекратить ожидание: Первый специалист/});
 const second=page.getByRole("button",{name:/^Прекратить ожидание: Второй специалист/});
 const refresh=page.getByRole("button",{name:"Проверить лист ожидания"});
 await first.focus();await page.keyboard.press("Enter");
 await expect(first).toBeDisabled();await expect.poll(()=>received).toBe(1);
 release();await expect(first).toHaveCount(0);await expect(refresh).toBeFocused();
 await second.focus();await page.keyboard.press("Enter");await expect(second).toBeDisabled();
 const unrelated=page.getByRole("textbox",{name:"Как к вам обращаться"});
 await unrelated.focus();
 await expect(unrelated).toBeFocused();
 await expect.poll(()=>received).toBe(2);
 release();await expect(second).toHaveCount(0);await expect(unrelated).toBeFocused();
 expect(removed).toEqual(["wait-one","wait-two"]);
});

// The purchase projection must not undermine the owner/session boundary.
for(const scenario of ["foreign-owner","revoked-session","unavailable","malformed-history"] as const){
 test(`academy purchases share the signed cabinet boundary: ${scenario}`,async({page})=>{
  const foreign="123e4567-e89b-42d3-a456-426614174099";
  const order={order_id:"123e4567-e89b-42d3-a456-426614174088",course_id:"123e4567-e89b-42d3-a456-426614174087",course_title:"Приватная покупка курса",ordered_at:"2026-10-12T10:00:00Z",amount_minor:150000,currency:"RUB",payment_state:"CREATED",provider_reference_recorded:false,entitlement_active:false,requires_reconciliation:false,next_action:"CONTINUE_CHECKOUT"};
  let responseChanged=false,reads=0;
  await page.route("**/v1/client/personal",route=>route.fulfill({json:makeView()}));
  await page.route("**/v1/academy/bank/orders",route=>{
   expect(route.request().method()).toBe("GET");reads++;
   if(!responseChanged)return route.fulfill({json:{identity_id:identity,orders:[order]}});
   if(scenario==="revoked-session")return route.fulfill({status:401,json:{code:"CLIENT_SESSION_EXPIRED"}});
   if(scenario==="unavailable")return route.fulfill({status:503,json:{message_safe:"История покупок недоступна."}});
   if(scenario==="malformed-history")return route.fulfill({json:{identity_id:identity,orders:[{...order,amount_minor:-1}]}});
   return route.fulfill({json:{identity_id:foreign,orders:[{...order,course_title:"Чужая покупка"}]}});
  });
  await page.goto("/personal");
  await expect(page.getByText(order.course_title)).toBeVisible();
  await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
  responseChanged=true;
  const before=reads;
  // Automatic/focus-refresh uses the same signed authority as initial read.
  await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
  await expect.poll(()=>reads).toBeGreaterThan(before);
  await expect(page.getByText(order.course_title)).toHaveCount(0);
  await expect(page.getByText("Чужая покупка")).toHaveCount(0);
  if(scenario==="foreign-owner"||scenario==="revoked-session"){
   await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();
   await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toHaveCount(0);
  }else{
   await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
   await expect(page.getByRole("region",{name:"Мои покупки курсов"}).getByRole("alert")).toBeVisible();
  }
 });
}

test("verified refund displays durable notice and explicitly blocks external delivery",async({page})=>{
 const row={...makeView().upcoming[0],state:"CANCELLED",order_id:"123e4567-e89b-42d3-a456-426614174020",consultation_purchase:{amount_minor:190000,currency:"RUB",attempt_state:"SUCCEEDED",payment_verified:true,refund_state:"SUCCEEDED",refund_verified_minor:190000,refund_notification_state:"INTENT_CREATED_TRANSPORT_BLOCKED",requires_reconciliation:false}};
 await page.route("**/v1/client/personal",r=>r.fulfill({json:{...makeView(true),upcoming:[],history:[row]}}));
 await page.goto("/personal");
 await expect(page.getByText(/Возврат подтверждён:/)).toBeVisible();
 await expect(page.getByText(/Уведомление о возврате зарегистрировано, внешняя доставка не подключена/)).toBeVisible();
 await expect(page.getByText(/Уведомление доставлено/)).toHaveCount(0);
});

test("purchase history deep link reads exact historical order and withdraws access after owner changes",async({page})=>{
 const order="123e4567-e89b-42d3-a456-426614174015",course="123e4567-e89b-42d3-a456-426614174016";
 const foreign="123e4567-e89b-42d3-a456-426614174017",other="123e4567-e89b-42d3-a456-426614174018";
 const base={order_id:order,course_id:course,course_title:"Историческая покупка",ordered_at:"2026-10-01T10:00:00Z",amount_minor:129900,currency:"RUB",
  payment_state:"SUCCEEDED",provider_reference_recorded:true,entitlement_active:true,entitlement_id:other,requires_reconciliation:false,next_action:"OPEN_COURSE"};
 const refund={...base,entitlement_active:false,refund_state:"SUCCEEDED",refund_id:other,refund_verified:true,next_action:"REFUNDED"};
 let account=identity,refunded=false,exactRefund=false,listUnavailable=false,exactReads=0;
 await page.route("**/v1/client/personal",route=>route.fulfill({json:{...makeView(),identity_id:account,upcoming:[],requests:[]}}));
 await page.route("**/v1/client/waitlist",route=>route.fulfill({json:{identity_id:account,entries:[]}}));
 await page.route("**/v1/academy/bank/orders**",route=>{
  expect(route.request().method()).toBe("GET");
  const path=new URL(route.request().url()).pathname;
  const expected=route.request().headers()["x-checkout-identity"];
  if(expected&&expected!==account)return route.fulfill({status:403,json:{}});
  if(path.endsWith("/"+order)){
   exactReads++;
   expect(expected).toBe(account);
   // Exact detail response may have raced a confirmed refund. The final signed
   // owner history must preempt the now-stale action.
   return account===identity?route.fulfill({json:exactRefund?refund:base}):route.fulfill({status:404,json:{}});
  }
  expect(path).toBe("/v1/academy/bank/orders");
  if(listUnavailable)return route.fulfill({status:503,json:{}});
  return route.fulfill({json:{identity_id:account,orders:account===identity?[refunded?refund:base]:[]}});
 });
 await page.goto("/personal");
 const history=page.getByRole("region",{name:"Мои покупки курсов"});
 await history.getByRole("link",{name:"Детали исходной покупки"}).click();
 const detail=page.getByRole("region",{name:"Детали покупки курса"});
 await expect(detail.getByText("Доступ к курсу: подтверждён",{exact:true})).toBeVisible();
 await expect(detail.getByRole("link",{name:"Перейти к курсу"})).toHaveAttribute("href",`/academy?tab=catalog&course-order=${order}#course-${course}`);
 refunded=true;
 await detail.getByRole("button",{name:"Проверить исходный заказ"}).click();
 await expect(detail.getByText("Возврат подтверждён сервером.",{exact:true})).toBeVisible();
 await expect(detail.getByRole("link",{name:"Перейти к курсу"})).toHaveCount(0);
 await expect(detail.getByText(/Фискальный чек не подтверждён/)).toBeVisible();
 expect(exactReads).toBeGreaterThanOrEqual(2);
 // The reverse race must never allow stale history to resurrect access.
 exactRefund=true;refunded=false;
 await detail.getByRole("button",{name:"Проверить исходный заказ"}).click();
 await expect(detail.getByText("Возврат подтверждён сервером.",{exact:true})).toBeVisible();
 await expect(detail.getByRole("link",{name:"Перейти к курсу"})).toHaveCount(0);
 // Even a list outage plus a stale exact reply cannot resurrect access after
 // the current owner has already received a signed terminal refund.
 listUnavailable=true;exactRefund=false;
 await detail.getByRole("button",{name:"Проверить исходный заказ"}).click();
 await expect(detail.getByText("Возврат подтверждён сервером.",{exact:true})).toBeVisible();
 await expect(detail.getByRole("link",{name:"Перейти к курсу"})).toHaveCount(0);
 listUnavailable=false;account=foreign;
 await page.evaluate(()=>window.dispatchEvent(new Event("focus")));
 await expect(page.getByText("Историческая покупка",{exact:true})).toHaveCount(0);
 await page.goto("/personal?course-order="+order);
 await expect(page.getByRole("region",{name:"Детали покупки курса"}).getByRole("alert")).toBeVisible();
 await expect(page.getByText("Историческая покупка",{exact:true})).toHaveCount(0);
});

test("earlier preference and withdrawal reconcile lost acknowledgements without duplicate mutations",async({page})=>{
 const start=new Date(Date.now()+72*3600000).toISOString(),end=new Date(Date.parse(start)+3600000).toISOString();
 const wait="123e4567-e89b-42d3-a456-426614174015";
 const entry={request:{id:wait,mode:"EARLIER",before:start,booking_id:booking},status:"WAITING",candidates:[]};
 let exists=false,posts=0,deletes=0;
 await page.route("**/v1/client/personal",route=>route.fulfill({json:{...makeView(),upcoming:[{...makeView().upcoming[0],starts_at:start,ends_at:end}]}}));
 await page.route(`**/v1/bookings/${booking}/reschedule-requests`,route=>route.fulfill({json:{booking:{booking_id:booking,state:"CONFIRMED",starts_at:start,ends_at:end},requests:[]}}));
 await page.route("**/v1/client/waitlist",async route=>{
  expect(route.request().headers()["x-waitlist-identity"]).toBe(identity);
  if(route.request().method()==="POST"){
   expect(route.request().postDataJSON()).toEqual({mode:"EARLIER",booking_id:booking,before:start});
   posts++;exists=true;return route.abort("failed");
  }
  return route.fulfill({json:{identity_id:identity,entries:exists?[entry]:[]}});
 });
 await page.route(`**/v1/client/waitlist/${wait}`,route=>{
  expect(route.request().method()).toBe("DELETE");expect(route.request().headers()["x-waitlist-identity"]).toBe(identity);
  deletes++;exists=false;return route.abort("failed");
 });
 await page.goto("/personal");
 await page.getByRole("button",{name:/^Найти более раннюю консультацию/}).click();
 await expect(page.getByRole("heading",{name:"Более ранняя консультация"})).toBeVisible();
 expect(posts).toBe(1);
 await page.getByRole("button",{name:/^Прекратить ожидание/}).click();
 await expect(page.getByRole("heading",{name:"Более ранняя консультация"})).toHaveCount(0);
 await expect(page.getByText("Нет запросов ожидания.")).toBeVisible();
 expect(deletes).toBe(1);expect(posts).toBe(1);
});

for(const status of [404,409,307] as const){
 test(`personal preference stale or mixed-rollout denial never replays to legacy route: ${status}`,async({page})=>{
  let puts=0,legacy=0,recoveryReads=0;
  const read=()=>({...makeView(),preferences:{...makeView().preferences,updated_at:"2026-10-12T10:00:00.000001Z"}});
  await page.route("**/v1/client/personal",r=>{
   if(r.request().headers()["x-client-personal-identity"]===identity) recoveryReads++;
   return r.fulfill({json:read()});
  });
  await page.route("**/v1/client/personal/preferences",r=>{legacy++;return r.fulfill({status:500});});
  await page.route("**/v1/client/personal/preferences/confirmed-owner",r=>{
   puts++;expect(r.request().headers()["x-client-personal-identity"]).toBe(identity);
   expect(r.request().postDataJSON().expected.updated_at).toBe("2026-10-12T10:00:00.000001Z");
   if(status===307)return r.fulfill({status,headers:{location:"/v1/client/personal/preferences"}});
   return r.fulfill({status,json:{}});
  });
  await page.goto("/personal");
  await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Черновик");
  await page.getByRole("button",{name:"Сохранить настройки"}).click();
  await expect(page.getByRole("alert").filter({hasText:status===409?"Данные уже изменились":"Не удалось подтвердить сохранение"})).toBeVisible();
  expect(puts).toBe(1);expect(legacy).toBe(0);expect(recoveryReads).toBe(status===307?1:0);
  await expect(page.getByText("Добро пожаловать, Черновик.",{exact:true})).toHaveCount(0);
 });
}

test("client continues beyond the reservation cap and abandons stale or foreign pages",async({page})=>{
  const held=Array.from({length:50},(_,i)=>({hold_id:`123e4567-e89b-42d3-a456-${(1000+i).toString().padStart(12,"0")}`,booking_id:`123e4567-e89b-42d3-a456-${(2000+i).toString().padStart(12,"0")}`,booking_materialized:false,state:"HELD",starts_at:"2027-01-02T12:00:00Z",expires_at:"2027-01-01T12:00:00Z",can_withdraw:true,reason:"NO_ORDER",revision:"a".repeat(64)}));
  const cursor=held[49].hold_id+"."+"b".repeat(64);
  const last={...held[0],hold_id:"123e4567-e89b-42d3-a456-000000009999",state:"CANCELLED",can_withdraw:false,reason:"TERMINAL"};
  let response:"valid"|"stale"|"foreign"="valid";let requests=0;
  await page.route("**/v1/client/personal",r=>r.fulfill({json:makeView()}));
  await page.route("**/v1/client/reservations**",r=>{
    const url=new URL(r.request().url());expect(r.request().method()).toBe("GET");requests++;
    if(!url.searchParams.has("after"))return r.fulfill({json:{identity_id:identity,items:held,next_cursor:cursor}});
    expect(url.searchParams.get("after")).toBe(cursor);
    if(response==="stale")return r.fulfill({status:409,json:{code:"RESERVATION_CONFLICT"}});
    return r.fulfill({json:{identity_id:response==="foreign"?booking:identity,items:[last],next_cursor:""}});
  });
  await page.goto("/personal");const panel=page.getByRole("region",{name:"Управление резервом консультации"});
  const refresh=panel.getByRole("button",{name:"Проверить резервы"}),next=panel.getByRole("button",{name:"Следующие резервы"}),withdraw=panel.getByRole("button",{name:"Снять неоплаченный резерв"});
  await refresh.click();await expect(withdraw).toHaveCount(50);await next.click();await expect(panel.getByText("Резерв снят. Этот раздел не подтверждает возврат.",{exact:true})).toBeVisible();await expect(withdraw).toHaveCount(0);await expect(next).toHaveCount(0);
  for(const failure of ["stale","foreign"] as const){response=failure;await refresh.click();await expect(withdraw).toHaveCount(50);await next.click();await expect(panel.getByRole("alert")).toContainText("Проверьте резерв заново");await expect(withdraw).toHaveCount(0);await expect(panel.getByText("Резерв снят. Этот раздел не подтверждает возврат.")).toHaveCount(0);}
  expect(requests).toBe(6);
});

 test("changed history anchor refreshes the signed history without clearing independent preferences",async({page})=>{
 let continuation=0,refresh=0;
 await page.route("**/v1/client/personal**",route=>{
  const url=new URL(route.request().url());if(url.pathname!=="/v1/client/personal")return route.fallback();
  if(url.searchParams.has("history_cursor")){continuation++;expect(route.request().headers()["x-client-personal-identity"]).toBe(identity);return route.fulfill({status:409,json:{code:"PERSONAL_HISTORY_CHANGED"}});}
  if(continuation){refresh++;expect(route.request().headers()["x-client-personal-identity"]).toBe(identity);return route.fulfill({json:makeView(true)});}
  return route.fulfill({json:makeView()});
 });
 await page.goto("/personal");await expect(page.getByText("Отменённая запись")).toBeVisible();
 await page.getByRole("textbox",{name:"Как к вам обращаться"}).fill("Несохранённое имя");
 await page.getByRole("button",{name:"Показать более ранние записи"}).click();
 await expect(page.getByText("История изменилась. Список обновлён с начала.")).toBeVisible();
 await expect(page.getByText("Отменённая запись")).toHaveCount(0);
 await expect(page.getByRole("textbox",{name:"Как к вам обращаться"})).toHaveValue("Несохранённое имя");
 expect(continuation).toBe(1);expect(refresh).toBe(1);
});

test("older history check-in retains exact confirmed row and unrelated unsaved profile draft",async({page})=>{
  const historical=makeView(true).history[0];
  const input={booking_id:historical.booking_id,progress_code:"IMPROVED",match_satisfaction:4};
  let posts=0,reads=0,firstLoads=0;
  await page.route("**/v1/client/personal**",route=>{
    const url=new URL(route.request().url());
    if(url.pathname!=="/v1/client/personal")return route.fallback();
    const more=url.searchParams.has("history_cursor");if(!more)firstLoads++;
    const value=makeView(more);
    const confirmed=more&&posts===1?{...value,history:[{...historical,client_progress:"IMPROVED",match_satisfaction:4},...value.history.slice(1)]}:value;
    return route.fulfill({status:200,json:confirmed});
  });
  await page.route("**/v1/client/personal/check-ins/confirmed-owner",route=>{
    posts++;expect(route.request().postDataJSON()).toEqual(input);
    expect(route.request().headers()["x-client-personal-identity"]).toBe(identity);
    return route.abort("failed");
  });
  await page.route("**/v1/client/personal/check-ins/"+historical.booking_id+"/confirmed-owner",route=>{
    reads++;expect(route.request().method()).toBe("GET");
    expect(route.request().headers()["x-client-personal-identity"]).toBe(identity);
    return route.fulfill({json:{...input,recorded_at:"2026-10-12T10:00:02Z",idempotent:true}});
  });
  await page.goto("/personal");
  const name=page.getByRole("textbox",{name:"Как к вам обращаться"});
  await name.fill("Несохранённый профиль");
  await page.getByRole("button",{name:"Показать более ранние записи"}).click();
  const history=page.getByRole("region",{name:"История встреч"});
  await history.getByRole("combobox",{name:"Самочувствие"}).selectOption("IMPROVED");
  await history.getByRole("combobox",{name:/^Насколько подошёл специалист/}).selectOption("4");
  const firstLoadsBeforeSubmit=firstLoads;expect(firstLoadsBeforeSubmit).toBeGreaterThan(0);
  await history.getByRole("button",{name:"Сохранить оценку"}).click();
  await expect(history.getByLabel("Ваша оценка")).toContainText("Контакт со специалистом: 4 из 5");
  await expect(name).toHaveValue("Несохранённый профиль");
  await expect(history.getByText("Отменённая запись")).toBeVisible();
  expect(posts).toBe(1);expect(reads).toBe(1);expect(firstLoads).toBe(firstLoadsBeforeSubmit);
});

test("consultation order and preparation readbacks use saved zone, never device time",async({page})=>{
 const profile={...makeView(),preferences:{display_name:"Анна",locale:"ru",time_zone:"Europe/Amsterdam"}};
 await page.route("**/v1/client/personal",route=>route.fulfill({json:profile}));
 const orderCreated="2027-10-31T00:30:00Z",starts="2027-10-31T01:30:00Z",ends="2027-10-31T01:50:00Z";
 const order={booking_id:booking,order_id:"123e4567-e89b-42d3-a456-426614174017",order_created_at:orderCreated,state:"PENDING_PAYMENT",starts_at:starts,ends_at:ends,specialist_name:"Ирина Тестовая",specialist_profession:"PSYCHOLOGIST",
  consultation_purchase:{amount_minor:10000,currency:"RUB",attempt_state:"NOT_STARTED",payment_verified:false,refund_state:"NOT_REQUESTED",requires_reconciliation:false}};
 await page.route("**/v1/client/personal/consultation-purchases?**",route=>{expect(route.request().method()).toBe("GET");return route.fulfill({json:{identity_id:identity,observed_at:ends,items:[order]}})});
 const blocked="BLOCKED_CAPTURE_ALLOCATION_UNVERIFIED";
 const terms={id:"123e4567-e89b-42d3-a456-426614174050",product_id:"123e4567-e89b-42d3-a456-426614174051",product_name:"Пять встреч",specialist_offer_id:"123e4567-e89b-42d3-a456-426614174052",service_name:"Консультация",revision:1,session_units:5,validity_days:90,amount_minor:825000,currency:"RUB",created_at:orderCreated,eligible:true,planned_unit_amounts_minor:[150000,160000,170000,170000,175000]};
 const prep={id:"123e4567-e89b-42d3-a456-426614174053",identity_id:identity,terms,state:"PREPARED",expires_at:starts,checkout_state:blocked,order_created:false,service_access:false};
 await page.route("**/v1/client/personal/consultation-packages",route=>{expect(route.request().method()).toBe("GET");return route.fulfill({json:{identity_id:identity,checkout_state:blocked,offers:[terms],preparations:[prep],current_preparations:[prep]}})});
 const writes:string[]=[];page.on("request",r=>{if(r.method()!=="GET"&&new URL(r.url()).pathname.startsWith("/v1/"))writes.push(r.url())});
 await page.goto("/personal");
 const purchases=page.getByRole("region",{name:"Мои заказы консультаций"});
 await purchases.getByRole("button",{name:"Проверить заказы консультаций"}).click();
 const created=purchases.locator('time[datetime="'+orderCreated+'"]'),begin=purchases.locator('time[datetime="'+starts+'"]'),end=purchases.locator('time[datetime="'+ends+'"]');
 await expect(created).toContainText(/02:30.*Europe\/Amsterdam, GMT\+02:00/);
 await expect(begin).toContainText(/02:30.*Europe\/Amsterdam, GMT\+01:00/);
 await expect(end).toContainText(/02:50.*Europe\/Amsterdam, GMT\+01:00/);
 await expect(purchases.getByText("Оплата не начата")).toBeVisible();
 const packages=page.getByRole("region",{name:"Пакеты консультаций",exact:true});
 await packages.getByRole("button",{name:"Проверить пакеты консультаций"}).click();
 await expect(packages.getByText(/До .*02:30.*Europe\/Amsterdam, GMT\+01:00.*заказ и запись не созданы/)).toBeVisible();
 expect(writes).toEqual([]);
});
