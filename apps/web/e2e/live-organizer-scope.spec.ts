import {test,expect} from "@playwright/test";
const owner="10000000-0000-0000-0000-000000000001",other="10000000-0000-0000-0000-000000000002",
 org="20000000-0000-0000-0000-000000000001",second="20000000-0000-0000-0000-000000000002",
 event="30000000-0000-0000-0000-000000000001",event2="30000000-0000-0000-0000-000000000002",attendee="40000000-0000-0000-0000-000000000001";
const record=(id:string,organization_id:string,title:string)=>({id,organization_id,title,state:"PUBLISHED",starts_at:"2030-01-01T10:00:00Z",ends_at:"2030-01-01T11:00:00Z",capacity:3,registered:1,recording_available:false,price_minor:0});
test("organizer late roster and old-node mutation cannot cross current scope",async({page})=>{
 let identity=owner,legacy=0,versioned=0;
 let release!:()=>void,seen!:()=>void;
 const delayed=new Promise<void>(r=>release=r),received=new Promise<void>(r=>seen=r);
 await page.route("**/v1/organizations",route=>route.fulfill({json:{organizations:identity===owner?[{id:org,name:"Первый организатор"},{id:second,name:"Второй организатор"}]:[{id:second,name:"Второй организатор"}]}}));
 await page.route(url=>/^\/v1\/organizations\/[^/]+\/live-events\/owner-v1$/.test(url.pathname),route=>{
  const id=new URL(route.request().url()).pathname.split("/")[3];
  expect(route.request().headers()["x-live-organization"]).toBe(id);
  return route.fulfill({json:{identity_id:identity,organization_id:id,page_limit:50,events:[id===org?record(event,org,"Закрытая встреча A"):record(event2,second,"Закрытая встреча B")]}});
 });
 await page.route("**/v1/live-events/"+event+"/participants/owner-v1",async route=>{
  expect(route.request().headers()["x-live-identity"]).toBe(owner);expect(route.request().headers()["x-live-organization"]).toBe(org);
  seen();await delayed;await route.fulfill({json:{identities:[attendee]}});
 });
 await page.route("**/v1/live-events/"+event2+"/cancel",route=>{legacy++;return route.fulfill({json:record(event2,second,"wrong legacy")})});
 await page.route("**/v1/live-events/"+event2+"/cancel/owner-v1",route=>{
  versioned++;expect(route.request().headers()["x-live-identity"]).toBe(other);expect(route.request().headers()["x-live-organization"]).toBe(second);
  return route.fulfill({status:404,body:"not found"});
 });
 await page.goto("/organization/live-events");
 const select=page.getByRole("combobox",{name:"Организация",exact:true});
 const a=page.getByRole("heading",{name:"Закрытая встреча A",exact:true}),b=page.getByRole("heading",{name:"Закрытая встреча B",exact:true});
 await expect(a).toBeVisible();
 await select.selectOption(org);await expect(a).toBeVisible();
 await page.getByRole("button",{name:"Управление участниками"}).click();await received;
 await select.selectOption(second);await expect(b).toBeVisible();release();
 await expect(a).toHaveCount(0);await expect(page.getByText(attendee,{exact:true})).toHaveCount(0);
 identity=other;await page.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
 await expect(b).toBeVisible();
 await page.getByRole("button",{name:"Отменить мероприятие"}).click();
 await expect(page.getByText("Доступ организатора не подтверждён. Обновите список мероприятий.")).toBeVisible();
 await expect(b).toHaveCount(0);expect(versioned).toBe(1);expect(legacy).toBe(0);
});
