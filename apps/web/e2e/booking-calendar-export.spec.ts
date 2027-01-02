import {expect,test} from "@playwright/test";
const id="123e4567-e89b-42d3-a456-426614174001";
const path="/v1/bookings/"+id+"/calendar.ics";
const owner="123e4567-e89b-42d3-a456-426614174002";
const personal={identity_id:owner,as_of:"2027-01-01T08:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
const ics=(revision:number)=>["BEGIN:VCALENDAR","VERSION:2.0","PRODID:-//APGIC//Booking Export//RU","CALSCALE:GREGORIAN","BEGIN:VEVENT","UID:0123456789abcdef0123456789abcdef@apgic.ru","SEQUENCE:"+revision,"DTSTAMP:20270101T070000Z","LAST-MODIFIED:20270101T070000Z","DTSTART:20270101T080000Z","DTEND:20270101T085000Z","SUMMARY:Встреча","CLASS:PRIVATE","STATUS:CONFIRMED","END:VEVENT","END:VCALENDAR",""].join("\r\n");

test("calendar export uses a fresh authenticated read and never downloads denied or stale data",async({page})=>{
 let outcome=401,revision=0,count=0,malformed=false,switched=false;
 await page.route("**/v1/client/personal",route=>{const expected=route.request().headers()["x-client-personal-identity"];if(expected&&switched)return route.fulfill({status:403,json:{code:"PERSONAL_SESSION_CHANGED"}});return route.fulfill({json:personal});});
 await page.route("**"+path,route=>{
  count++;expect(route.request().method()).toBe("GET");expect(route.request().headers()["x-client-personal-identity"]).toBe(owner);
  if(outcome!==200)return route.fulfill({status:outcome,json:{code:"CALENDAR_UNAVAILABLE"}});
  return route.fulfill({status:200,contentType:"text/calendar; charset=utf-8",body:malformed?ics(revision).replace("CLASS:PRIVATE\r\n",""):ics(revision)});
 });
 await page.goto("/bookings/"+id+"/calendar");
 const download=page.getByRole("button",{name:"Скачать актуальный файл .ics"});
 await download.click();await expect(page.getByRole("status")).toContainText("Войдите в APGIC");
 outcome=404;await download.click(); await expect(page.getByRole("status")).toContainText("Запись недоступна");
 outcome=409;await download.click();await expect(page.getByRole("status")).toContainText("Экспорт доступен только");
 outcome=200;revision=1;
 let downloadEvent=page.waitForEvent("download");await download.click();let received=await downloadEvent;
 expect(received.suggestedFilename()).toBe("apgic-appointment.ics");
 expect(await received.failure()).toBeNull();await expect(page.getByRole("status")).toContainText("Файл подготовлен");
 revision=2;downloadEvent=page.waitForEvent("download");await download.click();received=await downloadEvent;
 const file=await received.createReadStream(),parts:Buffer[]=[];for await(const chunk of file!)parts.push(Buffer.from(chunk));
 expect(Buffer.concat(parts).toString()).toBe(ics(2));
 outcome=409;await download.click();await expect(page.getByRole("status")).toContainText("Экспорт доступен только");
 expect(count).toBe(6);
 outcome=200;let unexpected=0;page.on("download",()=>unexpected++);
 malformed=true;await download.click();await expect(page.getByRole("status")).toContainText("Сервер не подтвердил файл календаря");
 malformed=false;switched=true;await download.click();await expect(page.getByRole("status")).toContainText("Сессия изменилась");
 expect(unexpected).toBe(0);expect(count).toBe(8);
});
