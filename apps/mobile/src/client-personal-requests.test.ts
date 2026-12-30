import test from "node:test";
import assert from "node:assert/strict";
import {parseClientPersonalView,requireRequestPage,mergeRequestPage,requestPagePath} from "../../../packages/contracts/src/client-personal.ts";
import {readPersonalRequestPage} from "./client-personal-session.ts";
const owner="11111111-1111-4111-8111-111111111111",foreign="22222222-2222-4222-8222-222222222222",time="2026-01-01T10:00:00.123456Z";
const row=(i:number)=>({id:`33333333-3333-4333-8333-${i.toString().padStart(12,"0")}`,state:"CONFIRMED",topics:["sleep"],created_at:time,free_text:"never retain",context:{private:"never retain"}});
const first=Array.from({length:10},(_,i)=>row(13-i)),tail=Array.from({length:3},(_,i)=>row(3-i)),after=first.at(-1)!.id;
const view=parseClientPersonalView({identity_id:owner,as_of:time,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:first,next_request_cursor:after});
test("request history exact reverse-time/UUID order, owner and continuation; metadata only",()=>{
 assert.ok(!JSON.stringify(view.requests).includes("never retain"));assert.equal(view.next_request_cursor,after);
 const page=requireRequestPage({identity_id:owner,as_of:time,items:tail},owner,after);
 assert.ok(!JSON.stringify(page).includes("never retain"));assert.equal(mergeRequestPage(view,page,after).requests.length,13);
 assert.throws(()=>requireRequestPage({identity_id:foreign,as_of:time,items:tail},owner,after));
 assert.throws(()=>requireRequestPage({identity_id:owner,as_of:time,items:[...tail].reverse()},owner,after));
 assert.throws(()=>requireRequestPage({identity_id:owner,as_of:time,items:tail,next_cursor:tail.at(-1)?.id},owner,after));
 assert.throws(()=>mergeRequestPage(view,requireRequestPage({identity_id:owner,as_of:time,items:[row(13)]},owner),after));
 assert.throws(()=>requestPagePath("invalid"));
});
test("native signed request page pins identity, GET only and rejects late session",async()=>{
 const session={baseURL:"https://personal.example",sessionCookie:"session=synthetic"};
 const send:typeof fetch=async(url,init)=>{assert.equal(new URL(String(url)).pathname,"/v1/client/personal/requests/confirmed-owner");assert.equal(new URL(String(url)).searchParams.get("after"),after);assert.equal(new Headers(init?.headers).get("x-client-personal-identity"),owner);assert.ok(!init?.method||init.method==="GET");return new Response(JSON.stringify({identity_id:owner,as_of:time,items:tail}),{status:200});};
 const page=await readPersonalRequestPage(session,owner,after,()=>true,send);assert.equal(page.items.length,3);
 let active=true;await assert.rejects(readPersonalRequestPage(session,owner,after,()=>active,async(...args)=>{active=false;return send(...args);}),/PERSONAL_SESSION_CHANGED/);
});
