import {expect, test} from "@playwright/test";

const signedOwner="123e4567-e89b-42d3-a456-426614174000";
test.beforeEach(async({page})=>{
 await page.route("**/v1/client/personal",route=>route.fulfill({json:{identity_id:signedOwner,as_of:"2026-10-12T10:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"Europe/Moscow"},upcoming:[],history:[],requests:[]}}));
});

test("R9 public event route remains truthful when feature gate is closed", async ({page}) => {
  await page.goto("/live-events");
  await expect(page.getByRole("heading", {name: "Встречи, вебинары и мастер-классы"})).toBeVisible();
  await expect(page.locator(".live-events-panel [role=alert]")).toContainText("Раздел пока не подключён.");
  await expect(page.getByText("Сейчас нет опубликованных мероприятий.")).toHaveCount(0);
});

test("R9 organizer route is discoverable without inventing media readiness", async ({page}) => {
  await page.goto("/organization/live-events");
  await expect(page.getByRole("heading", {name: "Групповые мероприятия"})).toBeVisible();
  await expect(page.getByText(/Публикация требует подтверждённого SFU-провайдера/)).toBeVisible();
  await expect(page.getByRole("button", {name: "Создать черновик"})).toBeDisabled();
});


test("R9 registration outage never disguises a registered visitor as unregistered",async({page})=>{
 let registrationStatus=503;
 await page.route("**/v1/live-events/123e4567-e89b-42d3-a456-426614174021",async route=>{
  await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({
   id:"123e4567-e89b-42d3-a456-426614174021",title:"Практикум",description:"Групповое мероприятие",format:"WORKSHOP",
   starts_at:"2026-12-01T12:00:00Z",ends_at:"2026-12-01T13:00:00Z",
   capacity:10,registered:2,state:"PUBLISHED",price_minor:0,recording_available:false
  })});
 });
 await page.route("**/v1/live-events/123e4567-e89b-42d3-a456-426614174021/registration",async route=>{
  await route.fulfill({status:registrationStatus,headers:{"X-Live-Registration-Conditional":"v1"},contentType:"application/json",body:JSON.stringify({code:"UNAVAILABLE"})});
 });
 await page.goto("/live-events/123e4567-e89b-42d3-a456-426614174021");
 await expect(page.getByRole("heading",{name:"Практикум"})).toBeVisible();
 await expect(page.getByText("Статус участия не подтверждён.")).toBeVisible();
 await expect(page.getByRole("button",{name:"Зарегистрироваться бесплатно"})).toHaveCount(0);
 await expect(page.getByRole("button",{name:"Получить защищённый вход в эфир"})).toHaveCount(0);
 registrationStatus=404;
 await page.getByRole("button",{name:"Повторить проверку регистрации"}).click();
 await expect(page.getByRole("button",{name:"Зарегистрироваться бесплатно"})).toBeEnabled();
 await expect(page.getByText("Статус участия не подтверждён.")).toHaveCount(0);
});

test("R9 unauthorized registration readback cannot enable event mutations",async({page})=>{
 await page.route("**/v1/live-events/123e4567-e89b-42d3-a456-426614174022",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   id:"123e4567-e89b-42d3-a456-426614174022",title:"Вебинар",description:"Программа",format:"WEBINAR",
   starts_at:"2026-12-01T12:00:00Z",ends_at:"2026-12-01T13:00:00Z",
   capacity:20,registered:1,state:"PUBLISHED",price_minor:0,recording_available:false
  })
 }));
 await page.route("**/v1/live-events/123e4567-e89b-42d3-a456-426614174022/registration",async route=>route.fulfill({
  status:401,contentType:"application/json",body:JSON.stringify({code:"SESSION_REQUIRED"})
 }));
 await page.goto("/live-events/123e4567-e89b-42d3-a456-426614174022");
 await expect(page.getByText("Для проверки регистрации требуется действующая сессия.")).toBeVisible();
 await expect(page.getByRole("button",{name:"Зарегистрироваться бесплатно"})).toHaveCount(0);
});


test("R9 cancelled registration can be rebooked only after canonical readback",async({page})=>{
 await page.route("**/v1/live-events/123e4567-e89b-42d3-a456-426614174023",async route=>route.fulfill({
  status:200,contentType:"application/json",body:JSON.stringify({
   id:"123e4567-e89b-42d3-a456-426614174023",title:"Повторная запись",description:"Вебинар",format:"WEBINAR",
   starts_at:"2026-12-01T12:00:00Z",ends_at:"2026-12-01T13:00:00Z",
   capacity:20,registered:1,state:"PUBLISHED",price_minor:0,recording_available:false
  })
 }));
 await page.route("**/v1/live-events/123e4567-e89b-42d3-a456-426614174023/registration",async route=>route.fulfill({
  status:200,headers:{"X-Live-Registration-Conditional":"v1"},contentType:"application/json",body:JSON.stringify({
   id:"123e4567-e89b-42d3-a456-426614174033",event_id:"123e4567-e89b-42d3-a456-426614174023",identity_id:signedOwner,event_state:"PUBLISHED",state:"CANCELLED",registered_at:"2026-11-19T10:00:00Z"
  })
 }));
 await page.goto("/live-events/123e4567-e89b-42d3-a456-426614174023");
 await expect(page.getByRole("button",{name:"Зарегистрироваться бесплатно"})).toBeEnabled();
 await expect(page.getByRole("button",{name:"Получить защищённый вход в эфир"})).toHaveCount(0);
});

test("R9 upgraded registration read and old mutation node never fall back to legacy write",async({page})=>{
 const event="123e4567-e89b-42d3-a456-426614174024";
 const path="**/v1/live-events/"+event;
 let legacyPosts=0,conditionalPosts=0,reads=0;
 await page.route(path,route=>route.fulfill({json:{
  id:event,title:"Смешанный выпуск",description:"Бесплатное участие",format:"GROUP",
  starts_at:"2030-01-01T10:00:00Z",ends_at:"2030-01-01T11:00:00Z",
  capacity:10,registered:0,state:"PUBLISHED",price_minor:0,recording_available:false
 }}));
 await page.route(path+"/registration",route=>{reads++;return route.fulfill({status:404,headers:{"X-Live-Registration-Conditional":"v1"},json:{code:"LIVE_EVENT_NOT_FOUND"}});});
 await page.route(path+"/registrations",route=>{legacyPosts++;return route.fulfill({status:201,json:{id:"unused"}});});
 await page.route(path+"/registrations/conditional-v1",route=>{
  expect(route.request().method()).toBe("POST");
  expect(route.request().headers()["x-live-identity"]).toBe(signedOwner);
  expect(route.request().headers()["x-live-registration"]).toBe("ABSENT");
  conditionalPosts++;
  // POST reached an old server, despite both GETs reaching the new server.
  return route.fulfill({status:404,body:"not found"});
 });
 await page.goto("/live-events/"+event);
 const register=page.getByRole("button",{name:"Зарегистрироваться бесплатно"});
 await expect(register).toBeEnabled();
 await register.click();
 await expect(page.getByText("Действие не подтверждено. Повторите проверку регистрации.")).toBeVisible();
 await expect(register).toHaveCount(0);
 await expect(page.getByText("Текущая регистрация подтверждена.",{exact:true})).toHaveCount(0);
 expect(legacyPosts).toBe(0);
 expect(conditionalPosts).toBe(1);
 expect(reads).toBe(2); // displayed owner read and action preflight only
});

test("R9 public catalog reaches event 101 and refreshes after stale cursor",async({page})=>{
 const ids=Array.from({length:101},(_,i)=>"00000000-0000-0000-0000-"+String(i+1).padStart(12,"0"));
 const events=ids.map((id,i)=>({id,title:"Catalog event "+(i+1),description:"Тестовое событие",format:"GROUP",starts_at:"2030-01-01T10:00:00Z",ends_at:"2030-01-01T11:00:00Z",capacity:3,registered:0,state:"PUBLISHED",price_minor:0,currency:"RUB",recording_available:false}));
 let stale=false,refresh=false;
 await page.route(/\/v1\/live-events(?:\?|$)/,route=>{
  const after=new URL(route.request().url()).searchParams.get("after");
  if(after){expect(after).toBe(ids[99]);if(stale)return route.fulfill({status:409,json:{code:"LIVE_EVENT_CONFLICT"}});return route.fulfill({json:{events:events.slice(100)}});}
  return route.fulfill({json:refresh?{events:events.slice(1)}:{events:events.slice(0,100),next_cursor:ids[99]}});
 });
 await page.goto("/live-events");
 await expect(page.getByRole("link",{name:"Catalog event 100",exact:true})).toBeVisible();
 await expect(page.getByRole("link",{name:"Catalog event 101",exact:true})).toHaveCount(0);
 await page.getByRole("button",{name:"Показать ещё"}).click();
 await expect(page.getByRole("link",{name:"Catalog event 101",exact:true})).toHaveAttribute("href","/live-events/"+ids[100]);
 await expect(page.getByRole("link",{name:"Catalog event 1",exact:true})).toHaveCount(1);
 await page.getByRole("button",{name:"Обновить мероприятия"}).click();
 await expect(page.getByRole("button",{name:"Показать ещё"})).toBeEnabled();
 stale=true;
 await page.getByRole("button",{name:"Показать ещё"}).click();
 await expect(page.locator(".live-events-panel").getByRole("alert")).toContainText("Список изменился");
 await expect(page.getByRole("link",{name:"Catalog event 100",exact:true})).toHaveCount(0);
 await expect(page.getByRole("button",{name:"Показать ещё"})).toHaveCount(0);
 refresh=true;
 await page.getByRole("button",{name:"Обновить мероприятия"}).click();
 await expect(page.getByRole("link",{name:"Catalog event 101",exact:true})).toBeVisible();
 await expect(page.getByRole("link",{name:"Catalog event 1",exact:true})).toHaveCount(0);
});

for(const scenario of ["exact","wrong-receipt","lost-ack","stale-readback","changed-before-click"] as const){
 test("R9 paid reservation reflects only exact current receipt: "+scenario,async({page})=>{
  const event="123e4567-e89b-42d3-a456-426614174121",holdID="123e4567-e89b-42d3-a456-426614174122",other="123e4567-e89b-42d3-a456-426614174123";
  const path="**/v1/live-events/"+event;
  const hold={id:holdID,event_id:event,product_id:other,price_minor:10000,currency:"RUB",state:"ACTIVE",expires_at:"2030-01-01T10:00:00Z",payment_available:false,payment_status:"NOT_STARTED",refund_status:"NONE"};
  let saved:typeof hold|null=null,posts=0,reads=0;
  await page.route(path,r=>r.fulfill({json:{id:event,title:"Резерв",description:"Тест",format:"GROUP",starts_at:"2030-01-01T12:00:00Z",ends_at:"2030-01-01T13:00:00Z",capacity:3,registered:0,reserved:saved?1:0,state:"PUBLISHED",price_minor:10000,recording_available:false,commercial_status:"RESERVATION_ONLY"}}));
  await page.route(path+"/registration",r=>r.fulfill({status:404,json:{code:"NOT_FOUND"}}));
  await page.route(path+"/seat-hold",async r=>{
   if(r.request().method()==="POST"){
    posts++;if(scenario!=="stale-readback")saved=hold;
    if(scenario==="lost-ack")return r.abort("connectionreset");
    const {payment_status,refund_status,...receipt}=hold;
    return r.fulfill({status:201,json:{...receipt,...(scenario==="wrong-receipt"?{id:other}:{})}});
   }
   reads++;if(scenario==="changed-before-click"&&reads>1)saved=hold;
   return r.fulfill({json:{event_id:event,identity_id:signedOwner,hold:saved}});
  });
  await page.goto("/live-events/"+event);
  await page.getByRole("button",{name:/^Временно зарезервировать место/}).click();
  const notice=scenario==="exact"?"Место временно зарезервировано. Оплата и доступ к мероприятию не предоставлены.":"Действие не подтверждено. Показан текущий резерв.";
  await expect(page.getByText(notice,{exact:true})).toBeVisible();
  expect(posts).toBe(scenario==="changed-before-click"?0:1);
  if(scenario!=="stale-readback")await expect(page.getByRole("button",{name:"Снять резерв"})).toBeVisible();
  await expect(page.getByRole("button",{name:"Получить защищённый вход в эфир"})).toHaveCount(0);
 });
}
