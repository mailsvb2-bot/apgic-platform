import {specialistWorkspaceFixture} from "./specialist-workspace-fixture";
import {expect,test,type Page} from "@playwright/test";
const booking="123e4567-e89b-42d3-a456-426614174001",identity="123e4567-e89b-42d3-a456-426614174000",key="123e4567-e89b-42d3-a456-426614174003";
// This scenario uses UTC for both browsers, and a fixed synthetic clock.
test.use({timezoneId:"UTC"});
const local=(d:Date)=>d.toISOString().slice(0,16);
for(const crossMonth of [false,true])for(const useRelative of [false,true])test(`client and specialist agree on exact minute (${useRelative?"relative":"absolute"}) without changing order or committing before approval${crossMonth?" across New Year":""}`,async({page,context})=>{
 // Same-month and real year-boundary cases are independent of runner date.
 // Absolute path adds two minutes in the intentional stale-anchor conflict.
 const now=new Date(crossMonth?Date.UTC(2026,11,29,23,useRelative?59:57):Date.UTC(2026,5,12,10,0));
 const start=new Date(now.getTime()+48*3600000);
 let actual=start.toISOString(),original=actual,proposal:string|null=null,proposalID=key,proposer="client",state="PENDING",conflict=false,loseDecision=false,loseProposal=false,proposalPosts=0,acceptances=0;
 const history:Array<{id:string;booking_id:string;original_start:string;original_end:string;proposed_start:string;created_at:string;mine:boolean;state:string}>=[];
 const ends=(s:string)=>new Date(Date.parse(s)+50*60000).toISOString();
 async function wire(p:Page,role:string){
  await p.route("**/v1/client/waitlist",r=>r.fulfill({json:{identity_id:identity,entries:[]}}));
  await p.route("**/v1/academy/bank/orders",r=>{
   expect(r.request().method()).toBe("GET");
   return r.fulfill({json:{identity_id:identity,orders:[]}});
  });
  await p.route("**/v1/client/personal",r=>r.fulfill({json:{identity_id:identity,as_of:new Date().toISOString(),preferences:{display_name:"Тест",locale:"ru",time_zone:"Europe/Moscow"},upcoming:[{booking_id:booking,state:"CONFIRMED",starts_at:actual,ends_at:ends(actual),specialist_name:"Ирина",specialist_profession:"PSYCHOLOGIST"}],history:[],requests:[]}}));
  await p.route("**/v1/specialist/schedule-policy",r=>r.fulfill({json:{identity_id:identity,policy:null}}));
  await p.route("**/v1/specialist/workspace?*",r=>{
   const range=new URL(r.request().url()).searchParams;
   const from=Date.parse(range.get("from")??""),until=Date.parse(range.get("until")??"");
   expect(Number.isFinite(from)&&Number.isFinite(until)&&from<until).toBe(true);
   // Match SpecialistWorkspace SQL: starts_at >= from AND starts_at < until.
   const rows=Date.parse(actual)>=from&&Date.parse(actual)<until?[{slot_id:"123e4567-e89b-42d3-a456-426614174004",booking_id:booking,booking_state:"CONFIRMED",starts_at:actual,ends_at:ends(actual),topic_id:"anxiety",editable:false,bookable:false,availability:"BOOKED"}]:[];
   return r.fulfill({json:specialistWorkspaceFixture(r,rows,identity)});
  });
  const row=()=>({id:proposalID,booking_id:booking,original_start:original,original_end:ends(original),proposed_start:proposal,created_at:start.toISOString(),mine:role===proposer,state});
  await p.route(url=>url.pathname==="/v1/bookings/"+booking+"/reschedule-requests",r=>{
   if(r.request().method()==="POST"){
    proposalPosts++;
    const input=r.request().postDataJSON();
    if(input.expected_original_start!==actual||input.expected_original_end!==ends(actual))return r.fulfill({status:409,json:{code:"RESCHEDULE_CONFLICT"}});
    expect(input.expected_original_start).toBe(actual);expect(input.expected_original_end).toBe(ends(actual));
    if(proposal)history.unshift({...row(),proposed_start:proposal,mine:false});
    original=actual;proposal=input.proposed_start;proposer=role;state="PENDING";
    proposalID=r.request().headers()["idempotency-key"];expect(proposalID).toMatch(/^[a-f0-9-]{36}$/i);
    if(loseProposal){loseProposal=false;return r.abort("connectionreset");}
    return r.fulfill({status:201,json:row()});
   }
   const pinned=new URL(r.request().url()).searchParams.get("receipt_id");
   if(pinned)expect(pinned).toBe(proposalID);
   return r.fulfill({json:{booking:{booking_id:booking,state:"CONFIRMED",starts_at:actual,ends_at:ends(actual)},requests:proposal?[row(),...history]:history}});
  });
  await p.route("**/v1/bookings/"+booking+"/reschedule-requests/*/decision",r=>{
   expect(role).not.toBe(proposer);
   const decision=r.request().postDataJSON().decision;
   if(conflict)return r.fulfill({status:409,json:{code:"RESCHEDULE_CONFLICT"}});
   state=decision;if(decision==="ACCEPTED"){actual=proposal!;acceptances++;}
   if(loseDecision){loseDecision=false;return r.abort("connectionreset");}
   return r.fulfill({json:row()});
  });
 }
 const specialist=await context.newPage();await page.clock.install({time:now});await specialist.clock.install({time:now});await wire(page,"client");await wire(specialist,"specialist");
 await page.goto("/personal");const toggle=page.getByRole("button",{name:/^Перенести консультацию \/ предложения: Ирина/});await expect(toggle).toHaveAttribute("aria-expanded","false");await toggle.focus();await page.keyboard.press("Enter");await expect(page.getByRole("button",{name:/^Скрыть предложения: Ирина/})).toHaveAttribute("aria-expanded","true");
 await expect(page.getByRole("link",{name:"Экспорт в календарь (.ics)"})).toHaveAttribute("href","/bookings/"+booking+"/calendar");
 if(!useRelative){
  // Another device moves the confirmed appointment after the user edits an
  // absolute date. A stale conditional POST cannot create a new proposal.
  await page.getByLabel("Новая дата и время").fill(local(new Date(start.getTime()+60000)));
  actual=new Date(start.getTime()+2*60000).toISOString();
  await page.getByRole("button",{name:"Предложить перенос"}).click();
  await expect(page.getByRole("alert").filter({hasText:"Время недоступно"})).toBeVisible();
  expect(proposal).toBeNull();
  await page.getByRole("button",{name:"Обновить предложения"}).click();
  await expect(page.getByLabel("Новая дата и время")).toHaveValue("");
  await expect(page.getByRole("alert").filter({hasText:"Исходное время записи изменилось"})).toBeVisible();
  await expect(page.getByRole("button",{name:"Предложить перенос"})).toBeDisabled();
 }
 const initial=actual,first=new Date(Date.parse(initial)+60000),before=proposalPosts;
 loseProposal=true;
 if(useRelative){await page.getByLabel(/Минут переноса/).fill("1");await page.getByRole("button",{name:"Рассчитать новую дату"}).click();await page.getByRole("button",{name:"Предложить рассчитанный перенос"}).click();}
 else {await page.getByLabel("Новая дата и время").fill(local(first));await page.getByRole("button",{name:"Предложить перенос"}).click();}
 await expect(page.getByText("Ожидает согласования",{exact:false})).toBeVisible();
 expect(actual).toBe(initial);expect(proposalPosts-before).toBe(1);await expect(page.getByRole("button",{name:"Согласиться"})).toHaveCount(0);
 await specialist.goto("/specialist");
 await specialist.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();
 const section=specialist.getByRole("region",{name:"Календарь и записи специалиста"});
 await expect(section.getByLabel("Месяц")).toHaveValue(initial.slice(0,7));
 await section.getByRole("button",{name:"Перенести консультацию / предложения"}).click();
 await expect(section.getByRole("link",{name:"Экспорт в календарь (.ics)"})).toHaveAttribute("href","/bookings/"+booking+"/calendar");
 conflict=true;const accept=section.getByRole("button",{name:/^Согласиться: .+ → /});await accept.focus();await specialist.keyboard.press("Enter");
 await expect(section.getByRole("alert").filter({hasText:"Время недоступно"})).toBeVisible();expect(actual).toBe(initial);await expect(accept).toBeFocused();
 conflict=false;loseDecision=true;await specialist.keyboard.press("Enter");await expect.poll(()=>actual).toBe(first.toISOString());await expect(section.getByLabel("Месяц")).toBeFocused();
 // The initiating client did not click Accept or reload: a fresh read of
 // the actual booking must move their outer calendar automatically.
 await page.clock.fastForward(61000);await expect(page.locator('time[datetime="'+first.toISOString()+'"]')).toBeVisible();
 // Specialist is now the initiator and the client accepts an earlier minute.
 const earlier=new Date(first.getTime()-7*60000-24*3600000);
 await expect(section.getByLabel("Месяц")).toHaveValue(first.toISOString().slice(0,7));
 if(crossMonth){
  // The old month has no current booking. Once the new owner-bound scope
  // has loaded, open its actual row rather than retaining stale panel state.
  expect(initial.slice(0,7)).not.toBe(first.toISOString().slice(0,7));
  const next=section.getByRole("button",{name:"Перенести консультацию / предложения"});
  await expect(next).toHaveAttribute("aria-expanded","false");
  await next.click();
 }
 await expect(section.getByRole("button",{name:"Скрыть предложения"})).toHaveAttribute("aria-expanded","true");
 if(useRelative){await section.getByLabel(/Направление переноса/).selectOption("earlier");await section.getByLabel(/Дней переноса/).fill("1");await section.getByLabel(/Минут переноса/).fill("7");await section.getByRole("button",{name:"Рассчитать новую дату"}).click();await section.getByRole("button",{name:"Предложить рассчитанный перенос"}).click();}
 else {await section.getByLabel("Новая дата и время").fill(local(earlier));await section.getByRole("button",{name:"Предложить перенос"}).click();}
 await expect(section.getByText("Ожидает согласования",{exact:false})).toBeVisible();expect(actual).toBe(first.toISOString());
 await expect(page.getByRole("button",{name:"Скрыть предложения"})).toBeVisible();await page.getByRole("button",{name:"Обновить предложения"}).click();const clientAccept=page.getByRole("button",{name:/^Согласиться: Ирина.+ → /});await clientAccept.focus();await page.keyboard.press("Enter");
 await expect.poll(()=>actual).toBe(earlier.toISOString());expect(acceptances).toBe(2);
 await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
 await expect(page.locator('time[datetime="'+earlier.toISOString()+'"]')).toBeVisible();await expect(page.getByRole("button",{name:/^Скрыть предложения: Ирина/})).toBeFocused();
 // Specialist initiator also converges, rather than reverting to the
 // historical accepted row for the first move.
 await specialist.clock.fastForward(61000);
 await expect(section.getByText("UTC",{exact:true})).toBeVisible();
 await expect(section.getByLabel("Месяц")).toHaveValue(earlier.toISOString().slice(0,7));
 const label=new Intl.DateTimeFormat("ru-RU",{dateStyle:"medium",timeStyle:"short",timeZone:"UTC"}).format(earlier);
 // The date also appears in the nested proposal history and its current-time
 // status. Only the exact linked calendar row proves the outer booking moved.
 const currentLink=specialist.getByRole("link",{name:"Открыть консультацию",exact:true}).and(specialist.locator(`a[href="/specialist/consultations/${booking}"]`));
 const currentRow=section.getByRole("listitem").filter({has:currentLink});
 await expect(currentRow).toHaveCount(1);
 await expect(currentRow).toBeVisible();
 await expect(currentRow.getByRole("link",{name:"Открыть консультацию",exact:true})).toHaveAttribute("href",`/specialist/consultations/${booking}`);
 await expect.poll(()=>currentRow.evaluate(row=>Array.from(row.childNodes).filter(node=>node.nodeType===Node.TEXT_NODE).map(node=>node.textContent??"").join("").replace(/\s+/g," ").trim())).toBe(`${label} · Тревога и стресс · Запись подтверждена ·`.replace(/\s+/g," ").trim());
});
