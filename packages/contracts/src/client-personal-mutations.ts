import {parseClientPersonalView,type ClientPersonalPreferences,type ClientPersonalCheckInInput,type ConfirmedPersonalCheckIn,personalProgressLabel} from "./client-personal.ts";

type Reply={status:number;ok:boolean;value:unknown};
export type PersonalMutationTransport=(path:string,init:RequestInit)=>Promise<Reply>;
export class PersonalMutationError extends Error {
 readonly reason:"SESSION"|"STALE"|"UNAVAILABLE"|"INVALID";
 constructor(reason:"SESSION"|"STALE"|"UNAVAILABLE"|"INVALID"){super(reason);this.reason=reason;}
}
const ownerHeader=(identity:string)=>({"X-Client-Personal-Identity":identity,"content-type":"application/json"});
function requireIdentity(identity:string){
 if(!/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(identity))throw new PersonalMutationError("SESSION");
}
function check(reply:Reply){
 if(reply.status===401||reply.status===403)throw new PersonalMutationError("SESSION");
 if(reply.status===409)throw new PersonalMutationError("STALE");
 if(reply.status>=300&&reply.status<400)throw new PersonalMutationError("UNAVAILABLE");
 if(!reply.ok)throw new PersonalMutationError("UNAVAILABLE");
}
function exactPreferences(raw:unknown,wanted:ClientPersonalPreferences,previous:ClientPersonalPreferences):ClientPersonalPreferences{
 if(!raw||typeof raw!=="object")throw new PersonalMutationError("INVALID");
 const p=raw as ClientPersonalPreferences;
 if(p.display_name!==wanted.display_name||p.locale!==wanted.locale||p.time_zone!==wanted.time_zone||
 typeof p.updated_at!=="string"||!Number.isFinite(Date.parse(p.updated_at))||p.updated_at===previous.updated_at)
  throw new PersonalMutationError("INVALID");
 return p;
}
export async function saveConfirmedPersonalPreferences(send:PersonalMutationTransport,identity:string,previous:ClientPersonalPreferences,draft:ClientPersonalPreferences){
 requireIdentity(identity);
 const wanted={display_name:draft.display_name.trim(),locale:draft.locale,time_zone:draft.time_zone};
 const expected={display_name:previous.display_name,locale:previous.locale,time_zone:previous.time_zone,...(previous.updated_at===undefined?{}:{updated_at:previous.updated_at})};
 let response:Reply|undefined;
 try{response=await send("/v1/client/personal/preferences/confirmed-owner",{method:"PUT",redirect:"error",headers:ownerHeader(identity),body:JSON.stringify({expected,preferences:wanted})});}catch{}
 if(response&&response.status<500){
  check(response);
  // A malformed successful acknowledgement is ambiguous, not a second PUT.
  try{return exactPreferences(response.value,wanted,previous);}catch{}
 }
 const read=await send("/v1/client/personal",{redirect:"error",headers:ownerHeader(identity)});
 check(read);
 const view=parseClientPersonalView(read.value);
 if(view.identity_id!==identity)throw new PersonalMutationError("SESSION");
 return exactPreferences(view.preferences,wanted,previous);
}

function exactCheckIn(value:unknown,input:ClientPersonalCheckInInput):ConfirmedPersonalCheckIn{
 if(!value||typeof value!=="object")throw new PersonalMutationError("INVALID");
 const v=value as ClientPersonalCheckInInput&{recorded_at?:string};
 if(v.booking_id!==input.booking_id||v.progress_code!==input.progress_code||v.match_satisfaction!==input.match_satisfaction||
 typeof v.recorded_at!=="string"||!Number.isFinite(Date.parse(v.recorded_at)))throw new PersonalMutationError("INVALID");
 return {booking_id:v.booking_id,progress_code:v.progress_code,recorded_at:v.recorded_at,...(v.match_satisfaction===undefined?{}:{match_satisfaction:v.match_satisfaction})};
}
export async function recordConfirmedPersonalCheckIn(send:PersonalMutationTransport,identity:string,input:ClientPersonalCheckInInput){
 requireIdentity(identity); requireIdentity(input.booking_id);
 if(!Object.hasOwn(personalProgressLabel,input.progress_code)||(input.match_satisfaction!==undefined&&(!Number.isInteger(input.match_satisfaction)||input.match_satisfaction<1||input.match_satisfaction>5)))throw new PersonalMutationError("INVALID");
 let response:Reply|undefined;
 try{response=await send("/v1/client/personal/check-ins/confirmed-owner",{method:"POST",redirect:"error",headers:ownerHeader(identity),body:JSON.stringify(input)});}catch{}
 if(response&&response.status<500){
  check(response);
  try{return exactCheckIn(response.value,input);}catch{}
 }
 const read=await send("/v1/client/personal/check-ins/"+encodeURIComponent(input.booking_id)+"/confirmed-owner",{redirect:"error",headers:ownerHeader(identity)});
 check(read);return exactCheckIn(read.value,input);
}
