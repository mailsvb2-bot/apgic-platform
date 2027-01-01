import assert from "node:assert/strict";
import {spawn,execFileSync} from "node:child_process";
import {createServer} from "node:https";
import {request} from "node:http";
import {mkdtempSync,readFileSync,rmSync} from "node:fs";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {fileURLToPath} from "node:url";
import {chromium} from "@playwright/test";

const api=process.env.APGIC_ORG_WORKSPACE_SCOPE_ORIGIN,f=JSON.parse(process.env.APGIC_ORG_WORKSPACE_SCOPE_FIXTURE||"{}");
assert.match(api??"",/^http:\/\/127\.0\.0\.1:\d+$/);
const signed=(cookie,owner)=>async(path,body,expected=owner)=>{const response=await fetch(api+path,{method:body===undefined?"GET":"POST",headers:{Cookie:cookie,"Content-Type":"application/json","X-Academy-Identity":expected},body:body===undefined?undefined:JSON.stringify(body)});if(!response.ok)throw Object.assign(Error("denied"),{status:response.status});return response.json()};
const port=19455,base="http://127.0.0.1:"+port,tlsBase="https://127.0.0.1:19456";
const temp=mkdtempSync(join(tmpdir(),"apg-org-scope-tls-")),cert=join(temp,"cert.pem"),key=join(temp,"key.pem");
execFileSync("openssl",["req","-newkey","rsa:2048","-nodes","-x509","-days","1","-subj","/CN=localhost","-keyout",key,"-out",cert],{stdio:"ignore"});
const proxy=createServer({key:readFileSync(key),cert:readFileSync(cert)},(req,res)=>{const u=request(base+req.url,{method:req.method,headers:req.headers},out=>{res.writeHead(out.statusCode??502,out.headers);out.pipe(res)});u.on("error",()=>{res.writeHead(502);res.end()});req.pipe(u)});
await new Promise(r=>proxy.listen(19456,"127.0.0.1",r));
const web=spawn(process.execPath,[fileURLToPath(new URL("../node_modules/next/dist/bin/next",import.meta.url)),"start","--hostname","127.0.0.1","--port",String(port)],{cwd:fileURLToPath(new URL("../",import.meta.url)),env:{...process.env,APGIC_API_ORIGIN:api},stdio:"inherit"});
try{
 let ready=false;for(let i=0;i<80;i++){try{if((await fetch(base+"/organization")).ok){ready=true;break}}catch{}await new Promise(r=>setTimeout(r,250))}assert.ok(ready);
 const browser=await chromium.launch({executablePath:process.env.APGIC_TEST_CHROMIUM_BINARY||undefined,args:["--no-sandbox","--disable-dev-shm-usage"]});
 async function session(width,cookie,work){
  const c=await browser.newContext({viewport:{width,height:844},ignoreHTTPSErrors:true});
  try{const setCookie=async value=>{const split=value.indexOf("=");await c.addCookies([{name:value.slice(0,split),value:value.slice(split+1),url:tlsBase,secure:true,httpOnly:true,sameSite:"Lax"}])};
   await c.route("**/*",route=>new URL(route.request().url()).origin===tlsBase?route.continue():route.abort());if(cookie)await setCookie(cookie);
   await work(await c.newPage(),setCookie);
  }finally{await c.close()}
 }



 try{for(const width of [390,1440]){
  const org=f["org"+width],otherOrg=f["otherOrg"+width],direction=f["direction"+width],draft=f["draft"+width],course=f["course"+width];
  const ownerCookie=f["owner"+width],otherCookie=f["other"+width];
  await session(width,ownerCookie,async(p,setCookie)=>{
   const orgA=p.getByRole("heading",{name:"Synthetic private organization A "+width,exact:true}),orgB=p.getByRole("heading",{name:"Synthetic private organization B "+width,exact:true}),product=p.getByText("Synthetic private learner product "+width,{exact:true});
   const switchAccount=async cookie=>{await setCookie(cookie);await p.evaluate(()=>window.dispatchEvent(new Event("apgic:client-session-established")))};
   await p.goto(tlsBase+"/organization");await orgA.waitFor();await product.waitFor();
   await p.getByLabel("Название продукта").fill("Unsaved scoped private name");
   await switchAccount(otherCookie);await orgB.waitFor({timeout:5000});
   assert.equal(await orgA.count(),0);assert.equal(await product.count(),0);assert.equal(await p.getByLabel("Название продукта").inputValue(),"");
   // Delay a legitimate A response after the API has authorized it. When B
   // becomes current, stale A state must never reappear.
   const path="**/v1/organizations/"+org+"/products/workspace-v1";
   let seen,release,finished;const received=new Promise(r=>seen=r),barrier=new Promise(r=>release=r),completed=new Promise(r=>finished=r);
   await p.route(path,async route=>{try{const response=await route.fetch();assert.equal(response.status(),200);assert.equal(response.headers()["x-organization-identity"],f["ownerID"+width]);seen();await barrier;await route.fulfill({response}).catch(()=>{});}finally{finished();}},{times:1});
   await switchAccount(ownerCookie);await received;
   await switchAccount(otherCookie);await orgB.waitFor();assert.equal(await product.count(),0);release();await completed;
   assert.equal(await orgA.count(),0);assert.equal(await product.count(),0);assert.equal(await p.getByLabel("Название продукта").inputValue(),"");
   await switchAccount(ownerCookie);await product.waitFor();
   // Publication and archival recover only by canonical reads after the
   // actual committed mutation response is dropped.
   const draftCard=p.locator(".organization-products li").filter({hasText:"Synthetic private draft "+width});
   let pub=0,pubReads=0;const publishPath="**/v1/organizations/"+org+"/products/"+draft+"/publish/workspace-v1";
   await p.route(publishPath,async route=>{pub++;const response=await route.fetch();assert.equal(response.status(),200);assert.equal((await response.json()).status,"PUBLISHED");await route.abort("failed");});
   await p.route(path,route=>{if(pub)pubReads++;return route.continue()});
   await draftCard.getByRole("button",{name:"Опубликовать",exact:true}).click();
   await draftCard.getByText("Опубликован",{exact:true}).waitFor();assert.equal(pub,1);assert.equal(pubReads,1);
   const archivePath="**/v1/organizations/"+org+"/directions/"+direction+"/archive/workspace-v1";let archival=0,archiveReads=0;
   await p.route(archivePath,async route=>{archival++;const response=await route.fetch();assert.equal(response.status(),200);assert.equal((await response.json()).directions[0].status,"ARCHIVED");await route.abort("failed")});
   await p.route("**/v1/organizations/"+org+"/workspace-v1",route=>{if(archival)archiveReads++;return route.continue()});
   await p.getByRole("button",{name:"Архивировать",exact:true}).click();
   await p.getByText("EDUCATION · ARCHIVED",{exact:true}).waitFor();assert.equal(archival,1);assert.equal(archiveReads,1);
   await product.waitFor();await draftCard.getByText("Опубликован",{exact:true}).waitFor();
   await p.reload();await p.getByText("EDUCATION · ARCHIVED",{exact:true}).waitFor();await product.waitFor();
  });
  // Independent client: new access is unavailable, previously enrolled
  // learner retains the canonical historical course and actual lesson.
  await session(width,f["learner"+width],async p=>{
   await p.goto(tlsBase+"/academy?tab=learning");
   const row=p.getByText(new RegExp("Synthetic public archive course "+width+" · версия")).locator("..");
   await row.getByRole("button",{name:"Продолжить",exact:true}).click();
   await p.getByRole("heading",{name:"Synthetic retained lesson "+width,exact:true}).waitFor();
  });
  await session(width,f["newLearner"+width],async p=>{
   await p.goto(tlsBase+"/academy?tab=catalog");
   const response=await p.evaluate(async id=>{const r=await fetch("/v1/academy/courses?selected="+id,{cache:"no-store"});return r.status},course);
   assert.equal(response,404);
   assert.equal(await p.locator("#course-"+course).count(),0);
  });

  // The actual absent-session user entry still creates one first organization
  // and a normal direction/product draft through the same canonical owners.
  await session(width,null,async p=>{
   await p.goto(tlsBase+"/organization");await p.getByLabel("Название организации").fill("Synthetic browser bootstrap "+width);
   const orgResponse=p.waitForResponse(r=>r.request().method()==="POST"&&new URL(r.url()).pathname==="/v1/organizations/workspace-v1");
   await p.getByRole("button",{name:"Создать организацию",exact:true}).click();
   const created=await orgResponse;assert.equal(created.status(),201);assert.equal(created.request().headers()["x-organization-identity"],"bootstrap");
   const identity=created.headers()["x-organization-identity"],orgID=(await created.json()).id;assert.match(identity,/^[a-f0-9-]{36}$/);
   await p.getByText("Организация создана. Вы добавлены как активный владелец.",{exact:true}).waitFor();
   await p.getByLabel("Название направления").fill("Synthetic browser direction "+width);
   const directionResponse=p.waitForResponse(r=>r.request().method()==="POST"&&new URL(r.url()).pathname==="/v1/organizations/"+orgID+"/directions/workspace-v1");
   await p.getByRole("button",{name:"Добавить направление",exact:true}).click();
   const directionSaved=await directionResponse;assert.equal(directionSaved.status(),201);assert.equal(directionSaved.request().headers()["x-organization-identity"],identity);
   const directionID=(await directionSaved.json()).directions[0].id;
   await p.getByText("Направление создано.",{exact:true}).waitFor();
   await p.getByLabel("Название продукта").fill("Synthetic browser draft "+width);
   await p.getByLabel("Направление продукта").selectOption(directionID);
   await p.getByLabel("Коммерческий владелец").fill("organization/"+orgID);
   await p.getByLabel("Авторы").fill("identity/"+identity);
   await p.getByLabel("Получатель выручки").fill("identity/"+identity);
   const productResponse=p.waitForResponse(r=>r.request().method()==="POST"&&new URL(r.url()).pathname==="/v1/organizations/"+orgID+"/products/workspace-v1");
   await p.getByRole("button",{name:"Создать черновик продукта",exact:true}).click();
   const saved=await productResponse;assert.equal(saved.status(),201);assert.equal(saved.request().headers()["x-organization-identity"],identity);assert.equal((await saved.json()).status,"DRAFT");
   await p.getByText("Synthetic browser draft "+width,{exact:true}).waitFor();
   // An owner who already has a product must be able to create a second
   // organization without a new account. All writes use the same signed identity.
   const secondName="Synthetic second organization "+width;
   await p.getByLabel("Название организации").fill(secondName,{timeout:5000});
   const secondResponse=p.waitForResponse(r=>r.request().method()==="POST"&&new URL(r.url()).pathname==="/v1/organizations/workspace-v1");
   await p.getByRole("button",{name:"Создать организацию",exact:true}).click();
   const secondCreated=await secondResponse;assert.equal(secondCreated.status(),201);assert.equal(secondCreated.request().headers()["x-organization-identity"],identity);assert.equal(secondCreated.headers()["x-organization-identity"],identity);
   const secondID=(await secondCreated.json()).id;assert.notEqual(secondID,orgID);
   await p.getByRole("heading",{name:secondName,exact:true}).waitFor();
   const selector=p.getByLabel("Текущая организация");assert.equal(await selector.inputValue(),secondID);
   await p.getByText("Продуктов пока нет.",{exact:true}).waitFor();assert.equal(await p.getByText("Synthetic browser draft "+width,{exact:true}).count(),0);
   await selector.selectOption(orgID);await p.getByText("Synthetic browser draft "+width,{exact:true}).waitFor();
   await p.reload();await selector.waitFor();await selector.selectOption(secondID);await p.getByRole("heading",{name:secondName,exact:true}).waitFor();
   await p.getByText("Продуктов пока нет.",{exact:true}).waitFor();
   assert.equal(await p.getByLabel("Название организации").inputValue(),"");
   const exactOrganizations=await p.evaluate(async owner=>{
    const response=await fetch("/v1/organizations/workspace-v1",{cache:"no-store",headers:{"X-Organization-Identity":owner}});
    return {status:response.status,owner:response.headers.get("X-Organization-Identity"),data:await response.json()};
   },identity);
   assert.equal(exactOrganizations.status,200);assert.equal(exactOrganizations.owner,identity);
   assert.deepEqual(exactOrganizations.data.organizations.map(o=>o.id).sort(),[orgID,secondID].sort());
   // An uncertain response must not make another organization implicitly or
   // leave the form enabled until the canonical signed list is recovered.
   const thirdName="Synthetic uncertain organization "+width;let thirdID,thirdPosts=0;
   await p.route("**/v1/organizations/workspace-v1",async route=>{
    if(route.request().method()!=="POST")return route.continue();
    thirdPosts++;const response=await route.fetch();assert.equal(response.status(),201);
    assert.equal(response.headers()["x-organization-identity"],identity);thirdID=(await response.json()).id;await route.abort("failed");
   });
   await p.getByLabel("Название организации").fill(thirdName);
   await p.getByRole("button",{name:"Создать организацию",exact:true}).click();
   await p.getByText(/Создание организации не подтверждено/).waitFor();
   assert.equal(await p.getByRole("button",{name:"Создать организацию",exact:true}).isEnabled(),false);
   await p.getByRole("button",{name:"Повторить загрузку организаций"}).click();
   await selector.locator("option").filter({hasText:thirdName}).waitFor({state:"attached"});
   await selector.selectOption(thirdID);await p.getByRole("heading",{name:thirdName,exact:true}).waitFor();
   await p.getByText("Продуктов пока нет.",{exact:true}).waitFor();
   assert.equal(thirdPosts,1);assert.equal(await selector.locator("option").count(),3);
   assert.equal(await p.getByLabel("Название организации").inputValue(),"");
   console.log("REAL_WEB_ORGANIZATION_MULTIPLE_OWNED_OK",width);
   console.log("REAL_WEB_ORGANIZATION_BOOTSTRAP_DRAFT_OK",width);
  });
  console.log("REAL_WEB_ORGANIZATION_WORKSPACE_SCOPE_OK",width);
 }}finally{await browser.close()}
}finally{web.kill("SIGTERM");if(web.exitCode===null)await new Promise(r=>web.once("exit",r));await new Promise(r=>proxy.close(r));rmSync(temp,{recursive:true,force:true})}
