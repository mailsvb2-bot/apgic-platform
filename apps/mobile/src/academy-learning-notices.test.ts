import {test} from "node:test";
import assert from "node:assert/strict";
import {readAcademyLearningNoticePage,saveAcademyNoticePreferences,requireAcademyLearningNoticePage,requireAcademyNoticePreferences,type AcademyNoticeRequest} from "../../../packages/contracts/src/academy-learning-notices.ts";
const owner="00000000-0000-4000-8000-000000000001",other="00000000-0000-4000-8000-000000000002",en="00000000-0000-4000-8000-000000000003",time="2027-01-01T10:00:00Z";
const prefs={enabled:true,learning_updates:true,assessment_results:true,certificate_updates:false};
const item={id:other,purpose:"ACADEMY_ASSESSMENT_REVIEWED",enrollment_id:en,course_title:"Synthetic course",created_at:time,state:"TRANSPORT_NOT_CONFIGURED"};
const page={identity_id:owner,observed_at:time,enabled:true,items:[item]};
const personal=(id=owner)=>({identity_id:id,as_of:time,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
const response=(value:unknown,status=200)=>({ok:status===200,status,value});
test("learning notices are exact owner, current category and no grade or delivered claim",async()=>{
 assert.equal(requireAcademyLearningNoticePage(page,owner).items.length,1);
 for(const row of [{...page,identity_id:other},{...page,enabled:false},{...page,items:[{...item,state:"DELIVERED"}]},{...page,items:[{...item,score:95}]},{...page,items:[item,item]}])assert.throws(()=>requireAcademyLearningNoticePage(row,owner));
 assert.throws(()=>requireAcademyNoticePreferences({...prefs,enabled:false}));
 for(const mode of ["success","optout","switch"]){let reads=0;
  const request:AcademyNoticeRequest=async(path,init)=>{
   if(path==="/v1/client/personal"){reads++;return response(personal(mode==="switch"&&reads>1?other:owner));}
   assert.equal(new Headers(init?.headers).get("X-Academy-Notification-Identity"),owner);
   return response(path.includes("learning-notices")?page:mode==="optout"?{...prefs,assessment_results:false}:prefs);
  };
  if(mode==="success")assert.equal((await readAcademyLearningNoticePage(request)).items.length,1);
  else await assert.rejects(readAcademyLearningNoticePage(request));
 }
});
test("preference unknown write acknowledgement recovered by one canonical read, never repeat mutation",async()=>{
 let posts=0,stored=prefs;
 const desired={...prefs,enabled:false,learning_updates:false,assessment_results:false};
 const request:AcademyNoticeRequest=async(path,init)=>{if(path==="/v1/client/personal")return response(personal());assert.equal(new Headers(init?.headers).get("X-Academy-Notification-Identity"),owner);if(init?.method==="POST"){posts++;stored=JSON.parse(String(init.body));throw Error("lost acknowledgement");}return response(stored);};
 assert.deepEqual((await saveAcademyNoticePreferences(request,owner,desired)).preferences,desired);assert.equal(posts,1);
});
