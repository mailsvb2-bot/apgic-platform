import assert from "node:assert/strict";
import {startOwnedNext} from "./owned-next-real-harness.mjs";
import {chromium} from "@playwright/test";

const api=process.env.APGIC_ACADEMY_CURRICULUM_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_CURRICULUM_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const {tlsBase,close}=await startOwnedNext({api,readyPath:"/academy",prefix:"apg-curriculum-tls-"});
try{
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 async function session(width,cookie,work){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(cookie);
   await work(await c.newPage(),setCookie);
  }finally{await c.close()}
 }
 try{for(const width of [390,1440]){
  await session(width,f.author,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy?tab=courses&course_id="+f.course+"&version_id="+f.version);
   const tree=p.getByRole("region",{name:"Дерево курса"}),action=p.getByRole("region",{name:"Действия с курсом"});
   await action.getByRole("button",{name:"Добавить ещё модуль"}).click();
   const module="Synthetic module "+width,lesson="Synthetic lesson "+width;
   await action.getByLabel("Название модуля").fill(module);
   let writes=0,reads=0,keys=new Map(),dropRead=width===1440,dropOutline=true,outlineFailures=0,ownerEpochScenario=false;
   const held=new Map(),seenHeld=new Set(),outlinePath=`/v1/academy/courses/${f.course}/versions/${f.version}/outline`;
   const waitHeld=async index=>{for(let i=0;i<100&&!held.has(index);i++)await new Promise(r=>setTimeout(r,50));assert.ok(held.has(index),"expected held outline "+index)};
   await p.route(url=>url.pathname===outlinePath,async route=>{
    if(dropOutline&&writes===1&&reads>0&&!dropRead){dropOutline=false;outlineFailures++;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});}
    else if(ownerEpochScenario&&(writes===3||writes===4)&&!seenHeld.has(writes)){
     const index=writes;seenHeld.add(index);const response=await route.fetch();assert.equal(response.status(),200);
     await new Promise(resolve=>held.set(index,resolve));await route.fulfill({response});
    }else await route.continue();
   });
   await p.route(url=>url.pathname.startsWith(`/v1/academy/courses/${f.course}/versions/${f.version}/modules`)&&(/\/modules$|\/lessons$|\/confirmed-owner$/.test(url.pathname)),async route=>{
    const req=route.request(),url=new URL(req.url()),path=url.pathname.replace(/\/confirmed-owner$/,"");assert.equal(req.headers()["x-academy-identity"],f.authorID);
    if(req.method()==="POST"){writes++;const key=req.headers()["idempotency-key"];assert.ok(key);keys.set(path,key);const committed=await route.fetch();assert.ok(committed.ok());await route.abort();}
    else{reads++;assert.equal(url.searchParams.get("request_id"),keys.get(path));if(dropRead){dropRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});}else await route.continue();}
   });
   await action.getByRole("button",{name:"Сохранить модуль"}).click();
   if(width===1440){await action.getByRole("button",{name:"Проверить сохранение материала"}).click();}
   await action.getByRole("button",{name:"Обновить программу без повторной записи"}).waitFor({timeout:5000});
   await p.getByText("Материал сохранён. Программа курса пока не подтверждена.",{exact:false}).waitFor({timeout:5000});
   assert.equal(await action.getByLabel("Название модуля").inputValue(),module);
   assert.equal(await action.getByRole("button",{name:"Повторить тот же запрос материала"}).count(),0);
   assert.equal(await p.getByRole("navigation",{name:"Редактирование курса"}).getByRole("button",{name:"2. Видео"}).isDisabled(),true);
   assert.equal(writes,1);assert.equal(outlineFailures,1);
   await action.getByRole("button",{name:"Обновить программу без повторной записи"}).click();
   await tree.getByRole("button",{name:new RegExp(module)}).waitFor();await action.getByRole("heading",{name:"Добавить урок"}).waitFor();
   await action.getByLabel("Название урока").fill(lesson);await action.getByLabel("Формат урока").selectOption("READING");await action.getByLabel("Содержание урока").fill("Synthetic readable lesson");
   await action.getByRole("button",{name:"Сохранить урок"}).click();await tree.getByText(lesson,{exact:false}).waitFor();
   assert.equal(writes,2);assert.equal(reads,width===1440?4:3);
   if(width===1440){
    ownerEpochScenario=true;
    const add=async title=>{
     await action.getByRole("button",{name:"Добавить ещё модуль"}).click();
     await action.getByLabel("Название модуля").fill(title);
     await action.getByRole("button",{name:"Сохранить модуль"}).click();
    };
    try{
     await add("Synthetic module before owner refresh");await waitHeld(3);
     await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));
     await p.getByRole("button",{name:"Открыть редактор",exact:true}).click();
     await tree.getByRole("button",{name:/Synthetic module before owner refresh/}).waitFor();
     await add("Synthetic module after owner refresh");await waitHeld(4);
     const returned=p.waitForResponse(r=>new URL(r.url()).pathname===outlinePath&&r.status()===200);
     held.get(3)();held.delete(3);await returned;
     await p.evaluate(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))));
     assert.equal(await action.getByLabel("Название модуля").inputValue(),"Synthetic module after owner refresh");
     assert.equal(await action.getByRole("button",{name:"Обновить программу без повторной записи"}).isDisabled(),true);
     held.get(4)();held.delete(4);
     await tree.getByRole("button",{name:/Synthetic module after owner refresh/}).waitFor();
     assert.equal(writes,4);assert.equal(reads,6);
     console.log("REAL_WEB_CURRICULUM_OWNER_EPOCH_OK",width);
    }finally{for(const resolve of held.values())resolve();}
   }
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await tree.getByText(lesson,{exact:false}).waitFor({state:"detached"});
  });console.log("REAL_WEB_CURRICULUM_LOST_ACK_OK",width);console.log("REAL_WEB_CURRICULUM_OUTLINE_RECOVERY_OK",width);
 }}finally{await browser.close()}
}finally{await close()}
