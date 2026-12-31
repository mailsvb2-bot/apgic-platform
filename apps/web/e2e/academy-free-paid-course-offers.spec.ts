import {expect,test} from "@playwright/test";

const courseID="11111111-1111-4111-8111-111111111111";
const versionID="22222222-2222-4222-8222-222222222222";

test("author saves paid price; learner cannot fake bank payment; free course can enroll",async({page})=>{
 let course={
  id:courseID,version_id:versionID,version_no:1,product_id:courseID,
  title:"Авторский курс",description:"Практика",state:"PUBLISHED",
  access_mode:"UNLISTED",price_minor:0,currency:"RUB"
 };
 const mutations:{path:string;body:unknown}[]=[];
 await page.route("**/v1/academy/**",async route=>{
  const request=route.request(),path=new URL(request.url()).pathname;
  const method=request.method(),body=method==="POST"?request.postDataJSON():undefined;
  let data:unknown={},status=200;
  if(method==="GET"){
   if(path==="/v1/academy/courses"||path==="/v1/academy/my-courses")data={courses:[course]};
   else if(path==="/v1/academy/my-enrollments")data={identity_id:courseID,enrollments:[]};
   else if(path==="/v1/academy/me/course-access")data={course_ids:[]};
   else if(path==="/v1/academy/bank/orders")data={identity_id:courseID,orders:[]};
   else if(path===`/v1/academy/courses/${courseID}/commercial-publication`)data={course_id:courseID,product_id:courseID,version_id:versionID,version_no:1,offer_revision:1,price_minor:course.price_minor,currency:"RUB",product_state:"PUBLISHED",seller_approved:false,can_publish:false,blocking_reason:"SELLER_NOT_APPROVED"};
   else if(path===`/v1/academy/courses/${courseID}/checkout/status`){status=404;data={code:"ACADEMY_NOT_FOUND"};}
   else if(path==="/v1/academy/me/certificates")data={certificates:[]};
   else if(path==="/v1/academy/review/attempts")data={attempts:[]};
   else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
   else if(path==="/v1/academy/author/cohorts")data={cohorts:[]};
   else if(path===`/v1/academy/courses/${courseID}/versions/${versionID}/outline`)data={state:"PUBLISHED",version_id:versionID,modules:[],lessons:[]};
   else if(path===`/v1/academy/courses/${courseID}/versions/${versionID}/rights/original`)
    data={confirmed:false,provenance_ref:""};
   else data={cohorts:[],lessons:[],attempts:[]};
  }else if(method==="POST"){
   mutations.push({path,body});
   if(path===`/v1/academy/courses/${courseID}/offer`){
    const offer=body as {access_mode:"FREE"|"PAID";price_minor:number};
    course={...course,access_mode:offer.access_mode,price_minor:offer.price_minor};
    data={course_id:courseID,...offer,currency:"RUB",revision:1};
   }else if(path===`/v1/academy/courses/${courseID}/checkout`){
    status=503;data={code:"ACADEMY_EXTERNAL_CHECKOUT_NOT_CONFIGURED",message_safe:"Оплата через Т-Банк пока не подключена."};
   }else if(path===`/v1/academy/courses/${courseID}/enroll-free`){
    expect(request.headers()["x-academy-identity"]).toBe(courseID);
    expect(body).toEqual({version_id:versionID});
    status=201;data={id:"33333333-3333-4333-8333-333333333333",identity_id:courseID,course_id:courseID,version_id:versionID,
     entitlement_id:"66666666-6666-4666-8666-666666666666",state:"ACTIVE",access_state:"ACTIVE"};
   }else{status=501;data={code:"UNMOCKED_MUTATION"}}
  }
  await route.fulfill({status,contentType:"application/json",body:JSON.stringify(data)});
 });
 await page.goto("/academy?tab=courses");
 await page.getByRole("button",{name:"Открыть редактор"}).click();
 const offer=page.getByRole("region",{name:"Доступ и стоимость курса"});
 await expect(offer.getByText(/Доступ не открыт/)).toBeVisible();
 await offer.getByLabel(/Платный/).check();
 await offer.getByRole("spinbutton",{name:"Цена курса в рублях"}).fill("2499");
 await offer.getByRole("button",{name:"Сохранить"}).click();
 await expect(offer.locator(".academy-offer-current strong")).toContainText(/Платный.*2.499/);
 await expect(offer.getByRole("status",{name:"Результат сохранения цены"})).toContainText("Сохранено: 2");
 const saveColor=await offer.getByRole("button",{name:"Сохранить"}).evaluate(el=>getComputedStyle(el).backgroundColor);
 const channel=saveColor.match(/\d+/g)?.map(Number)||[];
 expect(channel).toHaveLength(3);
 expect(channel[0]).toBeLessThan(55);
 expect(channel[2]).toBeGreaterThan(190); // APGIC blue, including hover transition
 expect(saveColor).not.toBe("rgb(22, 63, 49)"); // old dark-green theme
 expect(mutations.find(x=>x.path.endsWith("/offer"))?.body).toEqual({access_mode:"PAID",price_minor:249900});
 await page.getByRole("button",{name:"Каталог",exact:true}).click();
 const card=page.getByRole("article").filter({hasText:"Авторский курс"});
 await expect(card.getByText(/2.499.*₽/)).toBeVisible();
 await card.getByRole("button",{name:"Купить курс"}).click();
 await expect(card.getByRole("alert")).toContainText("Т-Банк пока не подключена");
 expect(mutations.filter(x=>x.path.endsWith("/enroll-free"))).toHaveLength(0);
 await page.getByRole("button",{name:"Мои курсы",exact:true}).click();
 await page.getByRole("button",{name:"Открыть редактор"}).click();
 await offer.getByLabel(/Открытый/).check();
 await offer.getByRole("button",{name:"Сохранить"}).click();
 await expect(offer.getByRole("status",{name:"Результат сохранения цены"})).toContainText("Сохранено: курс доступен бесплатно.");
 await page.getByRole("button",{name:"Каталог",exact:true}).click();
 await expect(card.getByText(/Бесплатно/)).toBeVisible();
 await card.getByRole("button",{name:"Начать бесплатно"}).click();
 await expect.poll(()=>mutations.filter(x=>x.path.endsWith("/enroll-free")).length).toBe(1);
 expect(mutations.filter(x=>x.path.endsWith("/checkout"))).toHaveLength(1);
});


test("R8 confirmed free enrollment survives lesson-read outage without duplicate enrollment",async({page})=>{
 let enrolled=false;
 let enrolPosts=0;
 const freeCourse={
  id:courseID,version_id:versionID,version_no:1,product_id:courseID,
  title:"Бесплатный курс",description:"Доступ открыт",state:"PUBLISHED",
  access_mode:"FREE",price_minor:0,currency:"RUB"
 };
 const enrollment={id:"33333333-3333-4333-8333-333333333333",
  identity_id:courseID,entitlement_id:"66666666-6666-4666-8666-666666666666",course_id:courseID,course_title:"Бесплатный курс",version_id:versionID,
  version_no:1,state:"ACTIVE",access_state:"ACTIVE"};
 await page.route("**/v1/academy/**",async route=>{
  const request=route.request();
  const path=new URL(request.url()).pathname;
  if(request.method()==="POST"&&path===`/v1/academy/courses/${courseID}/enroll-free`){
   expect(request.headers()["x-academy-identity"]).toBe(courseID);
   expect(request.postDataJSON()).toEqual({version_id:versionID});
   enrolPosts++;
   enrolled=true;
   return route.fulfill({status:201,json:enrollment});
  }
  if(path===`/v1/academy/enrollments/${enrollment.id}/learn`)
   return route.fulfill({status:503,json:{code:"LEARN_UNAVAILABLE"}});
  let data:unknown={};
  if(path==="/v1/academy/courses")data={courses:[freeCourse]};
  else if(path==="/v1/academy/my-courses")data={courses:[]};
  else if(path==="/v1/academy/my-enrollments")data={identity_id:courseID,enrollments:enrolled?[enrollment]:[],...(new URL(request.url()).searchParams.has("selected")?{progress:{action:"REVIEW_REQUIRED",total:0,completed:0}}:{})};
  else if(path==="/v1/academy/review/attempts")data={attempts:[]};
  else if(path==="/v1/academy/author/report")data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path==="/v1/academy/author/cohorts")data={cohorts:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:[]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else return route.fulfill({status:501,json:{code:"UNMOCKED",path}});
  return route.fulfill({status:200,json:data});
 });
 await page.goto("/academy?tab=catalog");
 await page.getByRole("button",{name:"Начать бесплатно"}).click();
 await expect(page.getByRole("status").filter({hasText:"Зачисление подтверждено сервером, но уроки временно не открылись"})).toBeVisible();
 await expect(page.getByRole("heading",{name:"Моё обучение",exact:true})).toBeVisible();
 await expect(page.getByRole("button",{name:"Продолжить"})).toBeVisible();
 expect(enrolPosts).toBe(1);
});


test("durable academy purchase recovers on fresh browser and automatic status refresh without duplicate checkout",async({page})=>{
 const buyer="44444444-4444-4444-8444-444444444444",order="55555555-5555-4555-8555-555555555555";
 const course={id:courseID,product_id:courseID,version_id:versionID,version_no:1,title:"Покупка тестового курса",description:"Практика",state:"PUBLISHED",access_mode:"PAID",price_minor:10000,currency:"RUB"};
 let stage="SENT",mutations=0,reads=0;
 const status=()=>({order_id:order,course_id:courseID,course_title:course.title,ordered_at:"2026-01-01T00:00:00Z",amount_minor:10000,currency:"RUB",payment_state:stage,provider_reference_recorded:true,entitlement_active:stage==="SUCCEEDED",...(stage==="SUCCEEDED"?{entitlement_id:"00000000-0000-0000-0000-000000000075"}:{}),requires_reconciliation:false,next_action:stage==="SUCCEEDED"?"OPEN_COURSE":"CHECK_STATUS"});
 await page.route("**/v1/academy/**",async route=>{
  const path=new URL(route.request().url()).pathname;let data:unknown={};
  if(route.request().method()==="POST"){mutations++;return route.fulfill({status:409,json:{code:"TEST_UNEXPECTED_MUTATION"}})}
  if(path==="/v1/academy/courses")data={courses:[course]};
  else if(path==="/v1/academy/my-courses")data={courses:[]};
  else if(path==="/v1/academy/my-enrollments")data={enrollments:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:stage==="SUCCEEDED"?[courseID]:[]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders"){reads++;data={identity_id:buyer,orders:[status()]};}
  else if(path.endsWith("/checkout/status"))data=status();
  else if(path.endsWith("/review/attempts"))data={attempts:[]};
  else if(path.endsWith("/author/cohorts"))data={cohorts:[]};
  else if(path.endsWith("/author/report"))data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  return route.fulfill({json:data});
 });
 await page.goto("/academy?tab=catalog");
 const card=page.locator(`#course-${courseID}`);
 await expect(card.getByText("Оплата не подтверждена. Проверяем состояние автоматически.")).toBeVisible();
 await expect(card.getByRole("button",{name:"Купить курс"})).toHaveCount(0);
 await page.evaluate(()=>sessionStorage.clear());await page.reload();
 await expect(card.getByText("Оплата не подтверждена. Проверяем состояние автоматически.")).toBeVisible();
 stage="SUCCEEDED";
 await expect(card.getByRole("button",{name:"Начать обучение"})).toBeVisible({timeout:15000});
 expect(mutations).toBe(0);expect(reads).toBeGreaterThanOrEqual(2);
});


test("saving paid price does not publish Commerce; explicit author action verifies product before catalog exposure",async({page})=>{
 let course={id:courseID,version_id:versionID,version_no:1,product_id:courseID,title:"Отдельная продажа курса",description:"Учебная программа",state:"PUBLISHED",access_mode:"PAID",price_minor:259900,currency:"RUB"};
 let published=false,seller=false,mutations=0,checked=0;
 const current=()=>({course_id:courseID,product_id:courseID,version_id:versionID,version_no:1,offer_revision:2,price_minor:course.price_minor,currency:"RUB",product_state:published?"PUBLISHED":"DRAFT",seller_approved:seller,can_publish:seller&&!published,...(!seller?{blocking_reason:"SELLER_NOT_APPROVED"}:{})});
 await page.route("**/v1/academy/**",async route=>{
  const path=new URL(route.request().url()).pathname,method=route.request().method();let data:unknown={};
  if(method==="POST"&&path.endsWith("/commercial-publication")){
   mutations++;expect(route.request().postDataJSON()).toEqual({expected_version_id:versionID,expected_offer_revision:2});
   if(!seller)return route.fulfill({status:409,json:{code:"ACADEMY_STATE_CONFLICT"}});
   published=true;return route.fulfill({json:current()});
  }
  if(method==="POST")return route.fulfill({status:409,json:{code:"UNEXPECTED_MUTATION"}});
  if(path==="/v1/academy/courses")data={courses:published?[course]:[]};
  else if(path==="/v1/academy/my-courses")data={courses:[course]};
  else if(path.endsWith("/commercial-publication")){checked++;data=current();}
  else if(path.endsWith("/outline"))data={state:"PUBLISHED",version_id:versionID,modules:[],lessons:[]};
  else if(path==="/v1/academy/my-enrollments")data={enrollments:[]};
  else if(path==="/v1/academy/me/course-access")data={course_ids:[]};
  else if(path==="/v1/academy/me/certificates")data={certificates:[]};
  else if(path==="/v1/academy/bank/orders")data={identity_id:courseID,orders:[]};
  else if(path.endsWith("/review/attempts"))data={attempts:[]};
  else if(path.endsWith("/author/report"))data={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  else if(path.endsWith("/cohorts"))data={cohorts:[]};
  return route.fulfill({json:data});
 });
 await page.goto("/academy?tab=courses");await page.getByRole("button",{name:"Открыть редактор"}).click();
 const region=page.getByRole("region",{name:"Коммерческая публикация курса"});
 await expect(region.getByText(/подтверждённое оператором подключение продавца/)).toBeVisible();
 await expect(region.getByRole("button",{name:"Опубликовать платное предложение"})).toHaveCount(0);
 seller=true;await region.getByRole("button",{name:"Проверить состояние продажи"}).click();
 await expect(region.getByRole("button",{name:"Опубликовать платное предложение"})).toBeVisible();
 const unsaved=page.getByRole("spinbutton",{name:"Цена курса в рублях"});
 await unsaved.fill("9999");await expect(region.getByRole("button",{name:"Опубликовать платное предложение"})).toBeDisabled();
 await unsaved.fill("2599");
 await region.getByRole("button",{name:"Опубликовать платное предложение"}).click();
 await expect(region.getByText(/Платное предложение опубликовано/)).toBeVisible();
 expect(mutations).toBe(1);expect(checked).toBeGreaterThanOrEqual(3);
 await page.getByRole("button",{name:"Каталог",exact:true}).click();
 await expect(page.locator(`#course-${courseID}`)).toBeVisible();
});

test("historical course enrollment blocks stale view and never falls back to unfenced enrollment",async({page})=>{
 const buyer="44444444-4444-4444-8444-444444444444",order="55555555-5555-4555-8555-555555555555",entitlement="00000000-0000-0000-0000-000000000075";
 const course={id:courseID,product_id:courseID,version_id:versionID,version_no:1,title:"Исходная покупка курса",description:"Практика",state:"PUBLISHED",access_mode:"PAID",price_minor:10000,currency:"RUB"};
 const paid={order_id:order,course_id:courseID,course_title:course.title,ordered_at:"2026-01-01T00:00:00Z",amount_minor:10000,currency:"RUB",payment_state:"SUCCEEDED",provider_reference_recorded:true,entitlement_active:true,entitlement_id:entitlement,requires_reconciliation:false,next_action:"OPEN_COURSE"};
 let armed=false,release=()=>{},received=()=>{};
 let readMode:"old-missing"|"old-method"|"malformed"|"canonical-missing"="old-missing";
 const historyReads:string[]=[];
 const waiting=new Promise<void>(r=>{received=r}),delayed=new Promise<void>(r=>{release=r});
 const writes:string[]=[];
 await page.route("**/v1/academy/**",async route=>{
  const request=route.request(),path=new URL(request.url()).pathname;let json:unknown={};
  if(request.method()==="POST"){
   writes.push(path);
   expect(path).toBe(`/v1/academy/courses/${courseID}/enroll-purchase`);
   expect(request.headers()["x-checkout-identity"]).toBe(buyer);
   expect(request.postDataJSON()).toEqual({order_id:order,entitlement_id:entitlement,version_id:versionID});
   return route.fulfill({status:404,json:{message_safe:"Узел старой версии."}});
  }
  if(path===`/v1/academy/courses/${courseID}/enroll-purchase`){
   expect(request.method()).toBe("GET");
   expect(request.headers()["x-checkout-identity"]).toBe(buyer);
   expect(Object.fromEntries(new URL(request.url()).searchParams)).toEqual({order_id:order,entitlement_id:entitlement});
   historyReads.push(readMode);
   if(readMode==="old-missing")return route.fulfill({status:404,json:{message_safe:"Узел старой версии: нет чтения покупки."}});
   if(readMode==="old-method")return route.fulfill({status:405,json:{message_safe:"Узел не поддерживает чтение покупки."}});
   if(readMode==="malformed")return route.fulfill({json:{}});
   return route.fulfill({status:404,json:{code:"ACADEMY_NOT_FOUND",message_safe:"Образовательный ресурс не найден."}});
  }
  if(path==="/v1/academy/courses")json={courses:[course]};
  else if(path==="/v1/academy/my-courses")json={courses:[]};
  else if(path==="/v1/academy/my-enrollments")json={enrollments:[]};
  else if(path==="/v1/academy/me/course-access")json={course_ids:[courseID]};
  else if(path==="/v1/academy/me/certificates")json={certificates:[]};
  else if(path==="/v1/academy/bank/orders")json={identity_id:buyer,orders:[paid]};
  else if(path===`/v1/academy/bank/orders/${order}`){if(armed){armed=false;received();await delayed;}json=paid;}
  else if(path.endsWith("/checkout/status"))json=paid;
  else if(path.endsWith("/review/attempts"))json={attempts:[]};
  else if(path.endsWith("/author/cohorts"))json={cohorts:[]};
  else if(path.endsWith("/author/report"))json={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
  return route.fulfill({json});
 });
 await page.goto(`/academy?tab=catalog&course-order=${order}#course-${courseID}`);
 const start=page.locator(`#course-${courseID}`).getByRole("button",{name:"Начать обучение"});
 await expect(start).toBeEnabled();armed=true;await start.click();await waiting;
 await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));release();
 await expect(page.getByRole("status").filter({hasText:"Проверка покупки прервана"})).toBeVisible();
 expect(writes).toEqual([]);expect(historyReads).toEqual([]);
 await start.click();
 await expect(page.getByRole("status").filter({hasText:"Узел старой версии: нет чтения покупки."})).toBeVisible();
 expect(writes).toEqual([]);
 readMode="old-method";await start.click();
 await expect(page.getByRole("status").filter({hasText:"Узел не поддерживает чтение покупки."})).toBeVisible();
 expect(writes).toEqual([]);
 readMode="malformed";await start.click();
 await expect(page.getByRole("status").filter({hasText:"Зачисление по исходной покупке не подтверждено"})).toBeVisible();
 expect(writes).toEqual([]);
 readMode="canonical-missing";await start.click();
 await expect(page.getByRole("status").filter({hasText:"Узел старой версии."})).toBeVisible();
 expect(historyReads).toEqual(["old-missing","old-method","malformed","canonical-missing"]);
 expect(writes).toEqual([`/v1/academy/courses/${courseID}/enroll-purchase`]);
});
