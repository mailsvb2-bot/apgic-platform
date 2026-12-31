import test from "node:test";
import assert from "node:assert/strict";
import * as history from "./native-purchased-entitlements.ts";
import * as contract from "../../../packages/contracts/src/free-live-registration-history.ts";
const identity="10000000-0000-4000-8000-000000000001",event="20000000-0000-4000-8000-000000000001",reg="30000000-0000-4000-8000-000000000001",other="40000000-0000-4000-8000-000000000001";
const stamp="2030-01-01T10:00:00.123456Z",newStamp="2030-01-01T10:00:00.123457Z";
const selected={id:reg,event_id:event,title:"Групповая встреча",starts_at:"2035-01-01T11:00:00Z",ends_at:"2035-01-01T12:00:00Z",registered_at:stamp,event_state:"PUBLISHED" as const,registration_state:"CANCELLED" as const};
const session={baseURL:"https://apgic.example",sessionCookie:"session=synthetic-owner"};
const personal=(id=identity)=>({identity_id:id,as_of:stamp,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
test("native canceled history re-registers exactly the selected episode and recovers lost acknowledgement with one write",async()=>{
 const rejoin=history.reregisterNativeFreeRegistrationFromHistory;
 assert.equal(typeof rejoin,"function");
 assert.equal(contract.freeLiveMayReregister(selected,Date.parse(selected.starts_at)-1),true);
 assert.equal(contract.freeLiveMayReregister(selected,Date.parse(selected.starts_at)),false);
 for(const state of ["LIVE","COMPLETED","CANCELLED"] as const)assert.equal(contract.freeLiveMayReregister({...selected,event_state:state}),false);
 assert.equal(contract.freeLiveMayReregister({...selected,registration_state:"REGISTERED"}),false);
 const scenarios=["lost-ack","stale-history","stale-registration","foreign","elapsed","old-node","old-write","unconfirmed-history","generation-lost"] as const;
 for(const scenario of scenarios){
  let writes=0,active=true;
  const item=scenario==="elapsed"?{...selected,starts_at:"2020-01-01T11:00:00Z"}:selected;
  const send:typeof fetch=async(url,init)=>{
   const path=new URL(String(url)).pathname,headers=new Headers(init?.headers);assert.equal(headers.get("Cookie"),session.sessionCookie);
   if(path==="/v1/client/personal")return Response.json(personal(scenario==="foreign"?other:identity));
   if(path==="/v1/live-events/me/registrations"){
    const row={...selected,registered_at:scenario==="stale-history"||writes&&scenario!=="unconfirmed-history"?newStamp:stamp,registration_state:writes&&scenario!=="unconfirmed-history"?"REGISTERED":"CANCELLED"};
    return Response.json({identity_id:identity,observed_at:stamp,items:[row]});
   }
   if(path==="/v1/live-events/"+event+"/registration"){
    if(scenario==="generation-lost")active=false;
    return Response.json({id:reg,event_id:event,identity_id:identity,registered_at:scenario==="stale-registration"||writes?newStamp:stamp,state:writes?"REGISTERED":"CANCELLED",event_state:"PUBLISHED"},{headers:{"X-Live-Registration-Conditional":scenario==="old-node"?"":"v1"}});
   }
   assert.equal(path,"/v1/live-events/"+event+"/registrations/conditional-v1");assert.equal(init?.method,"POST");assert.equal(headers.get("X-Live-Identity"),identity);assert.equal(headers.get("X-Live-Registration"),reg);assert.equal(headers.get("X-Live-Registered-At"),stamp);writes++;
   if(scenario==="old-write")return new Response(null,{status:404});
   throw Error("synthetic lost successful acknowledgement");
  };
  if(scenario==="lost-ack"){
   const value=await rejoin(session,identity,"",item,()=>active,send);
   assert.equal(value.page.items[0].registration_state,"REGISTERED");assert.equal(value.page.items[0].registered_at,newStamp);assert.equal(writes,1);
  }else{
   await assert.rejects(rejoin(session,identity,"",item,()=>active,send));
   assert.equal(writes,["old-write","unconfirmed-history"].includes(scenario)?1:0,scenario);
  }
 }
});
