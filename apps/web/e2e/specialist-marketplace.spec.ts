import {expect,test} from "@playwright/test";

const profile={
 id:"00000000-0000-0000-0000-000000000011",display_name:"Мария Смирнова",
 profession_code:"PSYCHOLOGIST",headline:"Психолог, работа с тревожностью",
 about:"Опора на навыки саморегуляции",experience_years:8,
 languages:["ru"],limitations:["Не работаю с детьми"],published_topics:["anxiety"],
 verified_review_count:0,
};

test("public marketplace supports filter, reviewed profile view and route back to confirmed selection",async({page})=>{
 await page.route("**/v1/specialists?*",async route=>{
  const url=new URL(route.request().url());
  const topic=url.searchParams.get("topic");
  await route.fulfill({json:{
   profiles:topic==="sleep"?[]:[profile],has_more:false,limit:10,offset:0,
   topic:topic??"",policy_version:"qualification-v1",sort:"DISPLAY_NAME_ASC"
  }});
 });
 await page.route("**/v1/specialists/00000000-0000-0000-0000-000000000011",async route=>{
  await route.fulfill({json:profile});
 });
 await page.route("**/v1/specialists/00000000-0000-0000-0000-000000000011/offers",r=>r.fulfill({json:{
   specialist_id:profile.id,offers:[],availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS"
 }}));
 await page.goto("/specialists");
 await expect(page.getByRole("heading",{name:"Выберите специалиста"})).toBeVisible();
 await expect(page.getByRole("heading",{name:"Мария Смирнова"})).toBeVisible();
 await page.getByLabel("Направление").selectOption("sleep");
 await expect(page.getByText("Сейчас нет опубликованных проверенных анкет")).toBeVisible();
 await page.getByLabel("Направление").selectOption("anxiety");
 await page.getByRole("link",{name:"Посмотреть анкету"}).click();
 await expect(page.getByRole("heading",{name:"Мария Смирнова",level:1})).toBeVisible();
 await expect(page.getByText("Опора на навыки саморегуляции")).toBeVisible();
 await expect(page.getByText("Не работаю с детьми")).toBeVisible();
 const continueLink=page.getByRole("link",{name:"Уточнить запрос и выбрать время"});
 await expect(continueLink).toHaveAttribute("href","/?specialist_id=00000000-0000-0000-0000-000000000011#start");
 await expect(page.getByText("evidence_ref")).toHaveCount(0);
});

test("revoked publication cannot be viewed even with a bookmarked direct URL",async({page})=>{
 await page.route("**/v1/specialists/00000000-0000-0000-0000-000000000011",async route=>{
  await route.fulfill({status:404,json:{code:"SPECIALIST_NOT_PUBLIC",message_safe:"Not public"}});
 });
 await page.goto("/specialist/00000000-0000-0000-0000-000000000011");
 await expect(page.getByRole("heading",{name:"Анкета не опубликована"})).toBeVisible();
 await expect(page.getByText("Опора на навыки саморегуляции")).toHaveCount(0);
});

test("specialist page shows only real API-backed offers and unheld slots",async({page})=>{
 const p={id:"00000000-0000-0000-0000-000000000011",display_name:"Мария Смирнова",
  profession_code:"PSYCHOLOGIST",headline:"",about:"",experience_years:1,
  published_topics:["anxiety"],languages:["ru"],limitations:[],verified_review_count:0};
 await page.route("**/v1/specialists/00000000-0000-0000-0000-000000000011",async r=>r.fulfill({json:p}));
 await page.route("**/v1/specialists/00000000-0000-0000-0000-000000000011/offers",async r=>r.fulfill({
  json:{specialist_id:p.id,availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS",offers:[{
   id:"00000000-0000-0000-0000-000000000022",topic_id:"anxiety",price_minor:230000,currency:"RUB",
   slots:[{slot_id:"slot-live",starts_at:"2026-12-14T11:00:00Z",ends_at:"2026-12-14T12:00:00Z"}]
  }]}
 }));
 await page.goto("/specialist/"+p.id);
 await expect(page.getByRole("heading",{name:"Что можно получить у этого специалиста"})).toBeVisible();
 await expect(page.getByText(/2.*300,00.*₽/)).toBeVisible();
 await expect(page.getByText(/Свободное время не резервируется при просмотре/)).toBeVisible();
 await expect(page.getByRole("link",{name:"Выбрать эту услугу и перейти к записи"})).toHaveAttribute("href",`/?specialist_id=${p.id}&offer_id=00000000-0000-0000-0000-000000000022#start`);
 await expect(page.getByRole("button",{name:"Забронировать"})).toHaveCount(0);
});

// Verified reputation cannot be self-authored. Five approved completed-session
// ratings can be rendered; no sample or unmoderated review means no stars.
test("verified reputation is shown only with independent sufficient evidence",async({page})=>{
 const p={...profile,verified_review_count:6,verified_rating:4.5};
 await page.route("**/v1/specialists/00000000-0000-0000-0000-000000000011",async r=>r.fulfill({json:p}));
 await page.route("**/v1/specialists/00000000-0000-0000-0000-000000000011/offers",async r=>r.fulfill({
  json:{specialist_id:p.id,offers:[],availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS"}
 }));
 await page.goto("/specialist/"+p.id);
 await expect(page.getByText(/Подтверждённый рейтинг: 4.5 \/ 5/)).toBeVisible();
});

test("new specialist registration appears explicitly unverified with no booking access",async({page})=>{
 const id="00000000-0000-4000-8000-000000001234";
 await page.route("**/v1/specialists/registrations?*",r=>r.fulfill({json:{profiles:[{
  id,display_name:"Сергей",profession_code:"PSYCHOLOGIST",verification_status:"UNVERIFIED"
 }]}}));
 await page.route("**/v1/specialists?*",r=>r.fulfill({json:{
  profiles:[],has_more:false,limit:10,offset:0,policy_version:"qualification-v1",sort:"DISPLAY_NAME_ASC",topic:""
 }}));
 await page.goto("/specialists");
 await expect(page.getByRole("heading",{name:"Сергей"})).toBeVisible();
 await expect(page.getByRole("status").getByText("Специализация не подтверждена")).toBeVisible();
 await expect(page.getByRole("link",{name:"Посмотреть анкету"})).toHaveCount(0);
 await expect(page.getByText("Сейчас нет опубликованных проверенных анкет")).toHaveCount(0);
 await expect(page.getByRole("button",{name:/Забронировать/})).toHaveCount(0);
});

test("catalogue navigates the second real verified page then opens that specialist, never a stale page",async({page})=>{
 const next={...profile,id:"00000000-0000-0000-0000-000000000111",display_name:"Специалист второй страницы"};
 const first=Array.from({length:10},(_,i)=>({...profile,id:`00000000-0000-0000-0000-0000000000${String(i+10).padStart(2,"0")}`,display_name:`Специалист ${i+1}`}));
 let corrupted=false;
 await page.route("**/v1/specialists/registrations?*",r=>r.fulfill({json:{profiles:[]}}));
 await page.route("**/v1/specialists?*",r=>{
  const url=new URL(r.request().url()),offset=Number(url.searchParams.get("offset")),topic=url.searchParams.get("topic")??"";
  return r.fulfill({json:{profiles:offset===0?first:[next],limit:10,offset:corrupted?0:offset,
   has_more:offset===0,topic,policy_version:"qualification-v1",sort:"DISPLAY_NAME_ASC"}});
 });
 await page.route("**/v1/specialists/"+next.id,r=>r.fulfill({json:next}));
 await page.route("**/v1/specialists/"+next.id+"/offers",r=>r.fulfill({json:{specialist_id:next.id,availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS",offers:[]}}));
 await page.goto("/specialists");
 await expect(page.getByRole("heading",{name:"Специалист 1",exact:true})).toBeVisible();
 await page.getByRole("button",{name:"Далее"}).click();
 await expect(page.getByRole("heading",{name:next.display_name})).toBeVisible();
 await expect(page.getByRole("heading",{name:"Специалист 1",exact:true})).toHaveCount(0);
 await expect(page.getByRole("button",{name:"Далее"})).toBeDisabled();
 await page.getByRole("button",{name:"Назад"}).click();
 await expect(page.getByRole("heading",{name:"Специалист 1",exact:true})).toBeVisible();
 corrupted=true;
 await page.getByRole("button",{name:"Далее"}).click();
 await expect(page.getByRole("alert").filter({hasText:"Не удалось получить проверенные анкеты"})).toBeVisible();
 await expect(page.getByRole("link",{name:"Посмотреть анкету"})).toHaveCount(0);
 corrupted=false;
 await page.getByRole("button",{name:"Повторить загрузку"}).click();
 await expect(page.getByRole("heading",{name:next.display_name})).toBeVisible();
 await page.getByRole("link",{name:"Посмотреть анкету"}).click();
 await expect(page.getByRole("heading",{name:next.display_name,level:1})).toBeVisible();
 await expect(page.getByRole("link",{name:"Уточнить запрос и выбрать время"})).toHaveAttribute("href",`/?specialist_id=${next.id}#start`);
});

test("profile clears when the publication is revoked between the profile and offer reads",async({page})=>{
 const id=profile.id;
 await page.route("**/v1/specialists/"+id,r=>r.fulfill({json:profile}));
 await page.route("**/v1/specialists/"+id+"/offers",r=>r.fulfill({status:404,json:{code:"SPECIALIST_NOT_PUBLIC"}}));
 await page.goto("/specialist/"+id);
 await expect(page.getByRole("heading",{name:"Анкета не опубликована"})).toBeVisible();
 await expect(page.getByText(profile.display_name)).toHaveCount(0);
 await expect(page.getByRole("link",{name:"Уточнить запрос и выбрать время"})).toHaveCount(0);
});

test("profile and offer payload cannot display another specialist or fabricated price",async({page})=>{
 let wrongProfile=true;
 await page.route("**/v1/specialists/"+profile.id,r=>r.fulfill({json:wrongProfile?{...profile,id:"another"}:profile}));
 await page.route("**/v1/specialists/"+profile.id+"/offers",r=>r.fulfill({json:{
   specialist_id:"another",availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS",
   offers:[{id:"bad",topic_id:"anxiety",price_minor:100,currency:"RUB",slots:[{slot_id:"invalid",starts_at:"2026-12-24T11:00:00Z",ends_at:"2026-12-24T12:00:00Z"}]}]
 }}));
 await page.goto("/specialist/"+profile.id);
 await expect(page.getByRole("heading",{name:"Анкета временно недоступна"})).toBeVisible();
 await expect(page.getByRole("link",{name:"Уточнить запрос и выбрать время"})).toHaveCount(0);
 wrongProfile=false;
 await page.reload();
 await expect(page.getByRole("heading",{name:profile.display_name,level:1})).toBeVisible();
 await expect(page.getByText(/Цена и время записи не подтверждены/)).toBeVisible();
 await expect(page.getByRole("link",{name:"Выбрать эту услугу и перейти к записи"})).toHaveCount(0);
});

test("all current specialist offers remain independently actionable across confirmed topics",async({page})=>{
 const p={...profile,published_topics:["anxiety","sleep"]};
 const anxiety="00000000-0000-4000-8000-000000000221",sleep="00000000-0000-4000-8000-000000000222";
 const start=new Date(Date.now()+86400000).toISOString(),end=new Date(Date.now()+90000000).toISOString();
 await page.route("**/v1/specialists/"+p.id,r=>r.fulfill({json:p}));
 await page.route("**/v1/specialists/"+p.id+"/offers",r=>r.fulfill({json:{specialist_id:p.id,availability_rule:"CURRENT_ELIGIBLE_UNHELD_SLOTS",offers:[
  {id:anxiety,topic_id:"anxiety",price_minor:190000,currency:"RUB",slots:[{slot_id:"anxiety-slot",starts_at:start,ends_at:end}]},
  {id:sleep,topic_id:"sleep",price_minor:240000,currency:"RUB",slots:[{slot_id:"sleep-slot",starts_at:start,ends_at:end}]}
 ]}}));
 await page.goto("/specialist/"+p.id);
 const anxietyCard=page.getByRole("listitem").filter({has:page.getByRole("heading",{name:"Консультация: Тревога и стресс"})});
 const sleepCard=page.getByRole("listitem").filter({has:page.getByRole("heading",{name:"Консультация: Сон"})});
 await expect(anxietyCard.getByRole("link",{name:"Выбрать эту услугу и перейти к записи"})).toHaveAttribute("href",`/?specialist_id=${p.id}&offer_id=${anxiety}#start`);
 await expect(sleepCard.getByText(/2.*400,00.*₽/)).toBeVisible();
 await sleepCard.getByRole("link",{name:"Выбрать эту услугу и перейти к записи"}).click();
 await expect(page).toHaveURL(new RegExp(`specialist_id=${p.id}.*offer_id=${sleep}.*#start`));
});
