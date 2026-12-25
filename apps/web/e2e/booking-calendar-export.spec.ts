import {expect,test} from "@playwright/test";
const id="123e4567-e89b-42d3-a456-426614174001";
const path="/v1/bookings/"+id+"/calendar.ics";
const ics=(revision:number)=>"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:stable@apgic.ru\r\nSEQUENCE:"+revision+"\r\nDTSTART:20270101T080000Z\r\nDTEND:20270101T085000Z\r\nSUMMARY:Встреча\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n";

test("calendar export uses a fresh authenticated read and never downloads denied or stale data",async({page})=>{
 let outcome=401,revision=0,count=0;
 await page.route("**"+path,route=>{
  count++;expect(route.request().method()).toBe("GET");
  if(outcome!==200)return route.fulfill({status:outcome,json:{code:"CALENDAR_UNAVAILABLE"}});
  return route.fulfill({status:200,contentType:"text/calendar; charset=utf-8",body:ics(revision)});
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
});
