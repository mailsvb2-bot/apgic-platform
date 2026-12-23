import {expect,test,type Page} from "@playwright/test";
const booking="123e4567-e89b-42d3-a456-426614174001",identity="123e4567-e89b-42d3-a456-426614174000",key="123e4567-e89b-42d3-a456-426614174003";
const local=(d:Date)=>new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,16);
test("client and specialist agree on exact minute without changing order or committing before approval",async({page,context})=>{
 const start=new Date(Date.now()+48*3600000);start.setSeconds(0,0);
 let actual=start.toISOString(),proposal:string|null=null,proposalID=key,proposer="client",state="PENDING",conflict=false,acceptances=0;
 const ends=(s:string)=>new Date(Date.parse(s)+50*60000).toISOString();
 async function wire(p:Page,role:string){
  await p.route("**/v1/client/waitlist",r=>r.fulfill({json:{entries:[]}}));
  await p.route("**/v1/client/personal",r=>r.fulfill({json:{identity_id:identity,as_of:new Date().toISOString(),preferences:{display_name:"Тест",locale:"ru",time_zone:"Europe/Moscow"},upcoming:[{booking_id:booking,state:"CONFIRMED",starts_at:actual,ends_at:ends(actual),specialist_name:"Ирина",specialist_profession:"PSYCHOLOGIST"}],history:[],requests:[]}}));
  await p.route("**/v1/specialist/workspace?*",r=>r.fulfill({json:{entries:[{slot_id:"live-slot",booking_id:booking,booking_state:"CONFIRMED",starts_at:actual,ends_at:ends(actual),topic_id:"anxiety",editable:false,bookable:false,availability:"BOOKED"}]}}));
  const row=()=>({id:proposalID,booking_id:booking,original_start:start.toISOString(),original_end:ends(start.toISOString()),proposed_start:proposal,created_at:start.toISOString(),mine:role===proposer,state});
  await p.route("**/v1/bookings/"+booking+"/reschedule-requests",r=>{
   if(r.request().method()==="POST"){
    proposal=r.request().postDataJSON().proposed_start;proposer=role;state="PENDING";
    proposalID=r.request().headers()["idempotency-key"];expect(proposalID).toMatch(/^[a-f0-9-]{36}$/i);
    return r.fulfill({status:201,json:row()});
   }
   return r.fulfill({json:{requests:proposal?[row()]:[]}});
  });
  await p.route("**/v1/bookings/"+booking+"/reschedule-requests/*/decision",r=>{
   expect(role).not.toBe(proposer);
   const decision=r.request().postDataJSON().decision;
   if(conflict)return r.fulfill({status:409,json:{code:"RESCHEDULE_CONFLICT"}});
   state=decision;if(decision==="ACCEPTED"){actual=proposal!;acceptances++;}
   return r.fulfill({json:row()});
  });
 }
 const specialist=await context.newPage();await wire(page,"client");await wire(specialist,"specialist");
 await page.goto("/personal");await page.getByRole("button",{name:"Перенести консультацию / предложения"}).click();
 const first=new Date(start.getTime()+60000);
 await page.getByLabel("Новая дата и время").fill(local(first));await page.getByRole("button",{name:"Предложить перенос"}).click();
 await expect(page.getByText("Ожидает согласования",{exact:false})).toBeVisible();
 expect(actual).toBe(start.toISOString());await expect(page.getByRole("button",{name:"Согласиться"})).toHaveCount(0);
 await specialist.goto("/specialist");
 await specialist.getByRole("navigation",{name:"Навигация кабинета специалиста"}).getByRole("button",{name:"Расписание"}).click();
 const section=specialist.getByRole("region",{name:"Календарь и записи специалиста"});
 await section.getByRole("button",{name:"Перенести консультацию / предложения"}).click();
 conflict=true;await section.getByRole("button",{name:"Согласиться"}).click();
 await expect(section.getByRole("alert").filter({hasText:"Время недоступно"})).toBeVisible();expect(actual).toBe(start.toISOString());
 conflict=false;await section.getByRole("button",{name:"Согласиться"}).click();await expect.poll(()=>actual).toBe(first.toISOString());
 // Specialist is now the initiator and the client accepts an earlier minute.
 const earlier=new Date(first.getTime()-7*60000);
 await section.getByRole("button",{name:"Перенести консультацию / предложения"}).click();
 await section.getByLabel("Новая дата и время").fill(local(earlier));await section.getByRole("button",{name:"Предложить перенос"}).click();
 await expect(section.getByText("Ожидает согласования",{exact:false})).toBeVisible();expect(actual).toBe(first.toISOString());
 await page.getByRole("button",{name:"Обновить предложения"}).click();await page.getByRole("button",{name:"Согласиться"}).click();
 await expect.poll(()=>actual).toBe(earlier.toISOString());expect(acceptances).toBe(2);
 await expect(page.getByRole("heading",{name:"Предстоящие записи"})).toBeVisible();
});
