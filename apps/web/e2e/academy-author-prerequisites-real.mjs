import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";
import {readAcademyCohortPage,confirmAcademyCohortJoin,academyCohortPrerequisiteLabels,academyCohortCanJoin} from "../../../packages/contracts/src/academy-cohort-readback.ts";

const api=process.env.APGIC_ACADEMY_PREREQUISITE_ORIGIN,f=JSON.parse(process.env.APGIC_ACADEMY_PREREQUISITE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const port=19451,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:19452";
const temp=mkdtempSync(join(tmpdir(),"apg-prerequisite-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(19452,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/academy")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 async function session(width,cookie,work){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());await setCookie(cookie);
   await work(await c.newPage(),setCookie);
  }finally{await c.close()}
 }

 try{for(const width of [390,1440]){
  const course=f["course"+width],version=f["version"+width],learner=f["learner"+width],learnerID=f["learner"+width+"ID"];
  let cohort;
  await session(width,f.author,async(p,setCookie)=>{
   await p.goto(tlsBase+"/academy?tab=courses&course_id="+course+"&version_id="+version);
   const editor=p.getByRole("region",{name:"Предварительные курсы для потока"});
   const initial=p.waitForResponse(r=>r.request().method()==="GET"&&new URL(r.url()).pathname==="/v1/academy/versions/"+version+"/prerequisites/confirmed-owner",{timeout:10000});
   await editor.getByRole("button",{name:"Открыть предварительные курсы"}).click();
   const first=await initial;assert.equal(first.status(),200);const firstPage=await first.json();assert.equal(firstPage.state,"DRAFT");assert.ok(firstPage.options.some(o=>o.version_id===f.priorVersion));
   try{await editor.getByLabel("Предварительный курс",{exact:true}).selectOption(f.priorVersion,{timeout:5000})}catch(e){console.log("PREREQUISITE_EDITOR_STATE",await editor.innerText());throw e}
   let writes=0,reads=0,committed=false,dropRead=width===1440;
   await p.route(url=>url.pathname==="/v1/academy/versions/"+version+"/prerequisites/confirmed-owner",async route=>{
    const req=route.request();assert.equal(req.headers()["x-academy-identity"],f.authorID);
    if(req.method()==="POST"){writes++;const response=await route.fetch();assert.equal(response.status(),200);assert.equal((await response.json()).required[0].version_id,f.priorVersion);committed=true;await route.abort("failed");}
    else if(committed){reads++;if(dropRead){dropRead=false;await route.fulfill({status:503,json:{code:"UNAVAILABLE"}});}else await route.continue();}
    else await route.continue();
   });
   await editor.getByRole("button",{name:"Добавить предварительный курс"}).click();
   if(width===1440)await editor.getByRole("button",{name:"Проверить предварительные курсы"}).click();
   await editor.getByText("Предварительные курсы подтверждены сервером.",{exact:true}).waitFor();assert.equal(writes,1);assert.equal(reads,width===1440?2:1);
   await editor.getByText("Synthetic foundational course · версия 1",{exact:false}).first().waitFor();
   await p.unroute(url=>url.pathname==="/v1/academy/versions/"+version+"/prerequisites/confirmed-owner").catch(()=>{});
   await p.getByRole("button",{name:"3. Публикация"}).click();
   await p.locator("#academy-original-rights").fill("Synthetic original author material");
   await p.getByRole("checkbox",{name:"Подтверждаю авторство и право публикации"}).check();
   await p.getByRole("button",{name:"Опубликовать курс"}).click();
   await p.getByRole("status").filter({hasText:"Курс опубликован"}).waitFor();
   await p.getByRole("heading",{name:"Synthetic advanced course "+width,exact:true}).locator("..").getByRole("button",{name:"Открыть редактор",exact:true}).click();
   const form=p.getByRole("heading",{name:"Учебные потоки преподавателя"}).locator("..").locator("form");
   await form.getByLabel("Название потока").fill("Synthetic prerequisite cohort "+width);
   const date=new Date(f.start);await form.getByLabel("Начало занятий").fill(new Date(date.getTime()-date.getTimezoneOffset()*60000).toISOString().slice(0,16));
   const response=p.waitForResponse(r=>r.request().method()==="POST"&&new URL(r.url()).pathname==="/v1/academy/versions/"+version+"/cohorts/confirmed-owner");
   await form.getByRole("button",{name:"Создать поток",exact:true}).click();
   cohort=(await (await response).json()).cohort.id;
   await p.getByText("Учебный поток создан и подтверждён сервером.",{exact:true}).waitFor();
   assert.ok(cohort);
   await setCookie(f.foreign);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")));await editor.waitFor({state:"detached"});
  });
  await session(width,learner,async(p)=>{
   const open=async id=>{await p.goto(tlsBase+"/academy?tab=catalog#course-"+id);const card=p.locator("#course-"+id);const response=p.waitForResponse(r=>r.request().method()==="POST"&&new URL(r.url()).pathname==="/v1/academy/courses/"+id+"/enroll-free");await card.getByRole("button",{name:"Начать бесплатно"}).click();const saved=await response;assert.ok(saved.ok());return saved.json()};
   const advanced=await open(course);
   const group=p.locator("article.panel").filter({has:p.getByText("Synthetic prerequisite cohort "+width,{exact:true})});
   await group.getByText("Для записи в поток завершите предварительные курсы:",{exact:true}).waitFor();
   await group.getByText("Synthetic foundational course · версия 1",{exact:true}).waitFor();
   assert.equal(await group.getByRole("button",{name:"Записаться в поток",exact:true}).isEnabled(),false);
   const scope={owner:learnerID,enrollment:advanced.id,version};
   let writes=0;const nativeRequest=async(path,body,owner)=>{if(body!==undefined)writes++;return signed(learner,owner)(path,body)};
   const before=await confirmAcademyCohortJoin(nativeRequest,scope,cohort);
   assert.equal(writes,0);assert.equal(academyCohortCanJoin(before),false);assert.deepEqual(academyCohortPrerequisiteLabels(before),["Synthetic foundational course · версия 1"]);
   await assert.rejects(signed(learner,learnerID)("/v1/academy/cohorts/"+cohort+"/join",{enrollment_id:advanced.id}),{status:409});
   const prior=await open(f.prior);assert.equal(prior.version_id,f.priorVersion);
   await p.getByRole("button",{name:"Отметить выполнение",exact:true}).click();
   await p.getByRole("button",{name:"Завершить курс и получить сертификат"}).click();
   await p.getByText("Курс завершён, сертификат подтверждён в APGIC.",{exact:true}).waitFor();
   const now=await readAcademyCohortPage(nativeRequest,scope,"",cohort);
   assert.equal(academyCohortCanJoin(now.cohorts[0]),true);assert.deepEqual(academyCohortPrerequisiteLabels(now.cohorts[0]),[]);
   await p.goto(tlsBase+"/academy?tab=learning");
   const row=p.getByText(new RegExp("Synthetic advanced course "+width+" · версия")).locator("..");
   await row.getByRole("button",{name:"Продолжить",exact:true}).click();
   await group.getByRole("button",{name:"Записаться в поток",exact:true}).click();
   await group.getByRole("button",{name:"Вы уже записаны",exact:true}).waitFor();
   const joined=await readAcademyCohortPage(nativeRequest,scope,"",cohort);
   assert.equal(joined.cohorts[0].is_member,true);assert.equal(writes,0);
   console.log("REAL_SIGNED_NATIVE_PREREQUISITE_READBACK_OK",width);
  });
  console.log("REAL_WEB_AUTHOR_PREREQUISITE_LEARNER_COHORT_OK",width);
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
