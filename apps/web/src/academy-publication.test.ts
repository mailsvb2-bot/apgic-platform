import {test} from "node:test";
import assert from "node:assert/strict";
import {academyPublicationPath,confirmAcademyPublication,confirmAcademyOriginalRights,readAcademyPublication,requireAcademyPublication,type AcademyPublicationRequest} from "../../../packages/contracts/src/academy-publication.ts";

const scope={owner:"11111111-1111-4111-8111-111111111111",course:"22222222-2222-4222-8222-222222222222",version:"33333333-3333-4333-8333-333333333333"};
const receipt={identity_id:scope.owner,course_id:scope.course,version_id:scope.version,state:"PUBLISHED"};
test("exact version publication: one write, lost response recovered independently",async()=>{
 const calls:string[]=[];
 const request:AcademyPublicationRequest=async (path,body,headers)=>{
  assert.equal(path,academyPublicationPath(scope));assert.equal(headers["X-Academy-Identity"],scope.owner);
  calls.push(body===undefined?"GET":"POST");if(body!==undefined)throw Error("lost acknowledgement");
  return receipt;
 };
 assert.equal((await confirmAcademyPublication(request,scope)).state,"PUBLISHED");
 assert.deepEqual(calls,["POST","GET"]);
 assert.throws(()=>requireAcademyPublication({...receipt,version_id:scope.course},scope));
 assert.throws(()=>requireAcademyPublication({...receipt,identity_id:scope.course},scope));
});
test("exact publication confirmation refuses stale server or wrong signed account",async()=>{
 let count=0;
 const unavailable:AcademyPublicationRequest=async(path,body)=>{count++;assert.equal(path,academyPublicationPath(scope));assert.equal(body,undefined);throw Object.assign(Error("old server"),{status:404})};
 await assert.rejects(()=>readAcademyPublication(unavailable,scope));assert.equal(count,1);
 const denied:AcademyPublicationRequest=async(path,body)=>{count++;assert.equal(path,academyPublicationPath(scope));assert.deepEqual(body,{});throw Object.assign(Error("owner mismatch"),{status:403})};
 await assert.rejects(()=>confirmAcademyPublication(denied,scope));assert.equal(count,2);
});
test("a definite version rejection stays rejected, and an unavailable readback is not success",async()=>{
 const conflict=Object.assign(Error("rights changed"),{status:409});
 await assert.rejects(()=>confirmAcademyPublication(async(_path,body)=>{if(body!==undefined)throw conflict;return {...receipt,state:"DRAFT"}},scope),e=>e===conflict);
 await assert.rejects(()=>confirmAcademyPublication(async(_path,body)=>{if(body!==undefined)return receipt;throw Error("unavailable GET")},scope));
});

test("ordinary rights declaration recovers lost acknowledgement with one write and exact readback",async()=>{
 const calls:string[]=[];let confirmed=false;
 const request:AcademyPublicationRequest=async(path,body,headers)=>{
  assert.equal(path,`/v1/academy/courses/${scope.course}/versions/${scope.version}/rights/original`);assert.equal(headers["X-Academy-Identity"],scope.owner);
  calls.push(body===undefined?"GET":"POST");if(body!==undefined){confirmed=true;throw Error("lost acknowledgement");}
  return confirmed?{confirmed:true,provenance_ref:"Собственный учебный материал"}:{confirmed:false};
 };
 assert.equal((await confirmAcademyOriginalRights(request,scope,"Собственный учебный материал",()=>true))?.confirmed,true);
 assert.deepEqual(calls,["GET","POST","GET"]);calls.length=0;
 assert.equal((await confirmAcademyOriginalRights(request,scope,"Повторная редакция",()=>true))?.provenance_ref,"Собственный учебный материал");
 assert.deepEqual(calls,["GET"]);
});
