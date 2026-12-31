import test from "node:test";
import assert from "node:assert/strict";
import {updateInstantPresence,instantPresenceMessage} from "./instant-now-client.ts";
const uuid=(n:number)=>"00000000-0000-4000-8000-"+String(n).padStart(12,"0");
const owner=uuid(1),offer=uuid(2),expires=new Date(Date.now()+300000).toISOString();
const config={baseURL:"http://127.0.0.1:8080",sessionCookie:"synthetic"};
const activeOffer={id:offer,product_id:uuid(3),topic_id:"anxiety",price_minor:190000,currency:"RUB",state:"ACTIVE"};
const response=(body:unknown)=>new Response(JSON.stringify(body),{status:200,headers:{"Content-Type":"application/json"}});

test("ordinary owned Duty enable and disable render exact canonical readback",async()=>{
 let current={specialist_identity_id:owner,offer_id:offer,state:"OFFLINE",version:1,available_until:undefined as string|undefined};
 const calls:string[]=[];
 const writes:unknown[]=[];
 const send=((url:RequestInfo|URL,init?:RequestInit)=>{
  const path=new URL(String(url)).pathname,method=init?.method??"GET";calls.push(method+" "+path);
  if(method==="PUT"){
   const body=JSON.parse(String(init?.body));writes.push(body);
   current={...current,version:current.version+1,state:body.available?"AVAILABLE_NOW":"OFFLINE",available_until:body.available?expires:undefined};
   return Promise.resolve(response(current));
  }
  return Promise.resolve(response(path.endsWith("/presence")?current:path.endsWith("/offers")?{offers:[activeOffer]}:{dispatches:[]}));
 }) as typeof fetch;
 const enabled=await updateInstantPresence(offer,true,{specialist_identity_id:owner,version:1},config,()=>true,send);
 assert.equal(enabled.acknowledgement,"CONFIRMED");assert.equal(enabled.view.presence.state,"AVAILABLE_NOW");
 assert.match(instantPresenceMessage(enabled),/Время окончания подтверждено сервером/);
 const disabled=await updateInstantPresence(offer,false,enabled.view.presence,config,()=>true,send);
 assert.equal(disabled.acknowledgement,"CONFIRMED");assert.equal(disabled.view.presence.state,"OFFLINE");
 assert.equal(instantPresenceMessage(disabled),"Дежурство выключено.");
 assert.deepEqual(writes,[{offer_id:offer,available:true},{offer_id:"",available:false}]);
 assert.equal(calls.filter(s=>s==="GET /v1/instant/presence").length,2);
});
