import {expect,test} from "@playwright/test";
const actor="00000000-0000-4000-8000-000000000001",org="00000000-0000-4000-8000-000000000002",product="00000000-0000-4000-8000-000000000003",offer="00000000-0000-4000-8000-000000000004",termsID="00000000-0000-4000-8000-000000000005",prepID="00000000-0000-4000-8000-000000000006",direction="00000000-0000-4000-8000-000000000007";
const blocked="BLOCKED_CAPTURE_ALLOCATION_UNVERIFIED";
const terms={id:termsID,product_id:product,product_name:"Пять встреч",specialist_offer_id:offer,service_name:"Индивидуальная консультация",revision:1,session_units:5,validity_days:90,amount_minor:825000,currency:"RUB",created_at:"2026-12-25T13:00:00Z",eligible:true,planned_unit_amounts_minor:[150000,160000,170000,170000,175000]};
const prep={id:prepID,identity_id:actor,terms,state:"PREPARED",expires_at:"2026-12-25T13:10:00Z",checkout_state:blocked,order_created:false,service_access:false};
const personal={identity_id:actor,as_of:terms.created_at,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const path="/v1/client/personal/consultation-packages";

test("organization owner explicitly authors package price and recovers saved revision without sale",async({page})=>{
 let saved=false,writes=0,reads=0,otherWrites:string[]=[];
 const directionRow={id:direction,organization_id:org,name:"Консультации",direction_type:"CONSULTATION",status:"ACTIVE"};
 await page.route("**/v1/**",async r=>{
  const pathname=new URL(r.request().url()).pathname,method=r.request().method();
  if(pathname==="/v1/account/email/status"&&method==="GET")return r.fulfill({json:{authenticated:true,identity_id:actor,email:"owner@example.invalid"}});
  if(pathname==="/v1/organizations/workspace-v1"&&method==="GET")return r.fulfill({headers:{"X-Organization-Identity":actor},json:{organizations:[{id:org,name:"Организация",status:"ACTIVE",directions:[directionRow]}]}});
  if(pathname===`/v1/organizations/${org}/products/workspace-v1`&&method==="GET")return r.fulfill({headers:{"X-Organization-Identity":actor},json:{products:[{id:product,name:terms.product_name,status:"PUBLISHED",owner_type:"ORGANIZATION",owner_id:org,commercial_owner_ref:`organization/${org}`,author_refs:[`identity/${actor}`],revenue_beneficiary_ref:`identity/${actor}`,organization_direction_id:direction}]}});
  if(pathname===`/v1/organizations/${org}/products/${product}/consultation-package-terms`){
   if(method==="GET"){reads++;return r.fulfill({json:{identity_id:actor,product_id:product,checkout_state:blocked,eligible_offers:[{id:offer,service_name:terms.service_name,topic_id:"anxiety"}],...(saved?{terms}:{})}});}
   expect(method).toBe("POST");expect(r.request().headers()["x-apgic-request"]).toBe("consultation-package-v1");expect(r.request().headers()["x-checkout-identity"]).toBe(actor);expect(r.request().headers()["idempotency-key"]).toMatch(/^[a-z0-9-]{36}$/i);
   expect(r.request().postDataJSON()).toEqual({specialist_offer_id:offer,expected_revision:0,session_units:5,validity_days:90,amount_minor:825000,currency:"RUB",planned_unit_amounts_minor:terms.planned_unit_amounts_minor});writes++;saved=true;return r.abort("connectionreset");
  }
  if(method!=="GET")otherWrites.push(pathname);throw Error(`unexpected route ${method} ${pathname}`);
 });
 await page.goto("/organization");
 const panel=page.getByRole("region",{name:"Условия пакета консультаций"});
 await panel.getByRole("button",{name:"Настроить пакет консультаций"}).click();
 await panel.getByLabel("Подтверждённая консультация").selectOption(offer);
 await panel.getByLabel("Число консультаций").fill("5");
 await panel.getByLabel("Срок после подтверждённой оплаты, дней").fill("90");
 await panel.getByLabel("Цена всего пакета в рублях").fill("8250");
 const plan=panel.getByLabel("Необязательный план стоимости консультаций, ₽ через точку с запятой");
 await plan.fill("1500;1600;1700;1700;1751");
 await expect(panel.getByRole("button",{name:"Сохранить условия без запуска продаж"})).toBeDisabled();
 await plan.fill("1500;1600;1700;1700;1750");
 await panel.getByRole("button",{name:"Сохранить условия без запуска продаж"}).click();
 await expect(panel.getByRole("status")).toContainText("Версия 1");
 await expect(panel.getByRole("status")).toContainText("8 250 ₽");
 await expect(panel.getByRole("status")).toContainText("План распределения цены сохранён");
 await expect(panel.getByText(/Подготовка не создаёт заказ/)).toBeVisible();
 expect(writes).toBe(1);expect(reads).toBeGreaterThanOrEqual(2);expect(otherWrites).toEqual([]);
});

test("client prepares exact quote, recovers lost reply, cancels and never orders or gains service access",async({page})=>{
 let prepared=false,cancelled=false,posts=0,cancels=0;const payments:string[]=[];
 await page.route("**/v1/client/personal",r=>r.fulfill({json:personal}));
 await page.route("**/v1/client/waitlist",r=>r.fulfill({json:{identity_id:actor,entries:[]}}));
 await page.route("**/v1/academy/bank/orders",r=>r.fulfill({json:{identity_id:actor,orders:[]}}));
 await page.route("**/v1/client/personal/consultation-packages",r=>r.fulfill({json:{identity_id:actor,checkout_state:blocked,offers:[terms],preparations:prepared?[{...prep,state:cancelled?"CANCELLED":"PREPARED"}]:[],current_preparations:prepared&&!cancelled?[prep]:[]}}));
 await page.route(`**${path}/${product}/preparation`,r=>{
  expect(r.request().method()).toBe("POST");expect(r.request().headers()["x-apgic-request"]).toBe("consultation-package-v1");expect(r.request().headers()["x-checkout-identity"]).toBe(actor);expect(r.request().headers()["idempotency-key"]).toBeTruthy();expect(r.request().postDataJSON()).toEqual({terms_id:termsID});posts++;prepared=true;return r.abort("connectionreset");
 });
 await page.route(`**${path}/preparations/${prepID}`,r=>{expect(r.request().method()).toBe("DELETE");cancels++;cancelled=true;return r.fulfill({json:{...prep,state:"CANCELLED"}});});
 page.on("request",r=>{if(r.method()!=="GET"&&/\/v1\/(?:orders|payments|slot-holds|bookings)/.test(new URL(r.url()).pathname))payments.push(r.url());});
 await page.goto("/personal");const panel=page.getByRole("region",{name:"Пакеты консультаций",exact:true});
 await panel.getByRole("button",{name:"Проверить пакеты консультаций"}).click();
 await expect(panel.getByText(/5 консультаций/)).toBeVisible();
 await expect(panel.getByText(/План распределения цены сохранён/)).toBeVisible();
 await panel.getByRole("button",{name:"Подготовить без оплаты: Пять встреч"}).click();
 await expect(panel.getByText(/Подготовлено без оплаты/)).toBeVisible();
 await expect(panel.getByText(/заказ и запись не созданы/)).toBeVisible();
 await expect(panel.getByRole("button",{name:"Подготовить без оплаты: Пять встреч"})).toBeDisabled();
 await panel.getByRole("button",{name:"Отменить подготовку: Пять встреч"}).click();
 await expect(panel.getByText(/Отменено/)).toBeVisible();
 expect(posts).toBe(1);expect(cancels).toBe(1);expect(payments).toEqual([]);
});

test("foreign package response revokes the cabinet instead of exposing prepared terms",async({page})=>{
 await page.route("**/v1/client/personal",r=>r.fulfill({json:personal}));
 await page.route("**/v1/client/waitlist",r=>r.fulfill({json:{identity_id:actor,entries:[]}}));
 await page.route("**/v1/academy/bank/orders",r=>r.fulfill({json:{identity_id:actor,orders:[]}}));
 await page.route("**/v1/client/personal/consultation-packages",r=>r.fulfill({json:{identity_id:org,checkout_state:blocked,offers:[terms],preparations:[],current_preparations:[]}}));
 await page.goto("/personal");const panel=page.getByRole("region",{name:"Пакеты консультаций",exact:true});
 await panel.getByRole("button",{name:"Проверить пакеты консультаций"}).click();
 await expect(page.getByRole("alert").filter({hasText:"Нет подтверждённой сессии"})).toBeVisible();await expect(panel).toHaveCount(0);
});
