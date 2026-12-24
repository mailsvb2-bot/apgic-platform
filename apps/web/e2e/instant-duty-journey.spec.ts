import {expect,test} from "@playwright/test";
const uuid=(n:number)=>"00000000-0000-4000-8000-"+String(n).padStart(12,"0");
const id=uuid(1),key=uuid(2),client=uuid(3),intent=uuid(4),specialist=uuid(5),offer=uuid(6),booking=uuid(7),hold=uuid(8),order=uuid(9);
const now=Date.now(),expires=new Date(now+5*60e3).toISOString(),starts=new Date(now+20*60e3).toISOString(),ends=new Date(now+25*60e3).toISOString();
const dispatch={id,request_key:key,client_identity_id:client,help_intent_id:intent,specialist_identity_id:specialist,offer_id:offer,topic_id:"anxiety",price_minor:190000,currency:"RUB",state:"EXPIRED",next_action:"RETRY_OR_BOOK_LATER",expires_at:expires,room_ready:false};
test("an expired Duty quote recovers its original owned paid R2 booking, then revocation removes the link",async({page})=>{
 let revoked=false;
 await page.route("**/v1/instant/**",async route=>{
  if(revoked){await route.fulfill({status:404,json:{code:"DUTY_NOT_FOUND"}});return;}
  if(route.request().url().endsWith("/fulfillment")){await route.fulfill({json:{dispatch_id:id,dispatch_state:"EXPIRED",booking_id:booking,booking_state:"CONFIRMED",payment_verified:true,next_action:"USE_R3_BOOKING_ACCESS_GATE",room_ready:false}});return;}
  await route.fulfill({json:dispatch});
 });
 await page.route("**/v1/bookings/**",async route=>{
  if(route.request().url().endsWith("/order")){await route.fulfill({json:{order_id:order,booking_id:booking,booking_state:"CONFIRMED",payment_state:"CAPTURED",amount_minor:190000,currency:"RUB",provider_id:"TBANK",payment_method:"BANK_CARD"}});return;}
  await route.fulfill({json:{booking_id:booking,hold_id:hold,state:"CONFIRMED",hold_expires_at:expires,starts_at:starts,ends_at:ends}});
 });
 await page.goto("/now");
 const link=page.getByRole("link",{name:"Открыть запись R2 и состояние оплаты"});
 await expect(link).toHaveAttribute("href","/bookings/"+booking);
 await expect(page.getByText("Оплата и запись подтверждены; доступ к звонку проверяет R3.")).toBeVisible();
 await expect(page.getByRole("button",{name:"Отменить обращение"})).toHaveCount(0);
 revoked=true;
 await expect(link).toHaveCount(0,{timeout:10000});
 await expect(page.getByRole("region",{name:"Быстрая консультация"}).getByRole("alert")).toContainText("Сессия или доступ");
});
