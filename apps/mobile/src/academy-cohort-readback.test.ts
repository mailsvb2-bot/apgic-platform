import test from "node:test";
import assert from "node:assert/strict";
import {confirmAcademyCohortJoin,readAcademyCohortPage,requireAcademyCohortPage,type AcademyCohortScope} from "../../../packages/contracts/src/academy-cohort-readback.ts";
const owner="00000000-0000-0000-0000-000000000001",enrollment="00000000-0000-0000-0000-000000000002",version="00000000-0000-0000-0000-000000000003",cohort="00000000-0000-0000-0000-000000000004",other="00000000-0000-0000-0000-000000000005";
const scope:AcademyCohortScope={owner,enrollment,version};
const page=(member=false)=>({identity_id:owner,enrollment_id:enrollment,version_id:version,cohorts:[{id:cohort,version_id:version,label:"Group",capacity:2,members:member?1:0,is_member:member,starts_at:new Date(Date.now()+3600000).toISOString()}]});
test("lost ACK recovers exact canonical membership with one POST",async()=>{
 let member=false,posts=0,reads=0;
 const row=await confirmAcademyCohortJoin(async(path,body,expected)=>{assert.equal(expected,owner);if(body){posts++;assert.deepEqual(body,{enrollment_id:enrollment});member=true;throw Error("lost ACK")}reads++;assert.ok(path.includes("selected="+cohort));return page(member)},scope,cohort);
 assert.equal(row.is_member,true);assert.equal(posts,1);assert.equal(reads,2);
});
test("ambiguous response followed by failed read permits GET-only reconciliation",async()=>{
 let calls:string[]=[];
 await assert.rejects(confirmAcademyCohortJoin(async(path,body)=>{calls.push(body?"POST":"GET");if(calls.length===1)return page();throw Error("offline")},scope,cohort));
 assert.deepEqual(calls,["GET","POST","GET"]);
 const row=await confirmAcademyCohortJoin(async(path,body)=>{assert.equal(body,undefined);return page(true)},scope,cohort,true);assert.equal(row.is_member,true);
});
test("explicit authority denial does not reconcile or write again",async()=>{
 let reads=0;
 await assert.rejects(confirmAcademyCohortJoin(async(_,body)=>{if(body)throw Object.assign(Error("denied"),{status:403});reads++;return page()},scope,cohort),{status:403});assert.equal(reads,1);
});
test("foreign owner/version/selected/cursor refused before display",async()=>{
 assert.throws(()=>requireAcademyCohortPage({...page(),identity_id:other},scope),{status:403});
 assert.throws(()=>requireAcademyCohortPage({...page(),version_id:other},scope),{status:403});
 assert.throws(()=>requireAcademyCohortPage(page(),scope,other),{status:403});
 assert.throws(()=>requireAcademyCohortPage({...page(),next_cursor:other+"."+cohort},scope),{status:403});
 await assert.rejects(readAcademyCohortPage(async()=>{throw Error("network must not be used")},scope,other+"."+cohort),{status:403});
});
test("canonical admission denial cannot be overridden by client time and capacity",async()=>{
 let posts=0;const denied=page();Object.assign(denied.cohorts[0],{can_join:false});
 const result=await confirmAcademyCohortJoin(async(_,body)=>{if(body)posts++;return denied},scope,cohort);
 assert.equal(result.is_member,false);assert.equal(posts,0);
});
