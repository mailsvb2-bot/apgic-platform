import {exactInstantParts,compareExactInstants} from "./exact-instant.ts";
import {validLiveSeatID} from "./live-event-seat.ts";
import {requireLiveEventNotices} from "./live-event-notices.ts";
import {requireParticipantAttendance} from "./live-event-participant-attendance.ts";
import type {LiveRegistration} from "./r9-live-events.ts";

export type FreeRegistrationScope={identity:string;registration:LiveRegistration|null;conditional:boolean};
export type FreeRegistrationOperation="registrations"|"unregister";
// A v1 capability read is only an affordance. A versioned mutation path is the
// actual rollout fence: old nodes return 404 instead of discarding guards.
export function freeRegistrationMutationPath(event:string,method:FreeRegistrationOperation):string{
 if(!validLiveSeatID(event)||method!=="registrations"&&method!=="unregister")throw new Error("LIVE_REGISTRATION_INVALID");
 return "/v1/live-events/"+event+"/"+method+"/conditional-v1";
}
type Receipt=Pick<LiveRegistration,"id"|"event_id"|"identity_id"|"state"|"registered_at">;

const exactInstant=(value:string)=>exactInstantParts(value,"LIVE_REGISTRATION_INVALID");
const compareInstant=(a:string,b:string)=>compareExactInstants(a,b,"LIVE_REGISTRATION_INVALID");
/** Same registration episode, including sub-millisecond precision. */
export function sameFreeRegistrationEpisode(a:Pick<Receipt,"id"|"event_id"|"registered_at">,b:Pick<Receipt,"id"|"event_id"|"registered_at">):boolean{
 return a.id===b.id&&a.event_id===b.event_id&&compareInstant(a.registered_at,b.registered_at)===0;
}
function receipt(raw:unknown,event:string,identity:string):Receipt{
 const r=raw as Receipt|null;
 if(!r||!validLiveSeatID(r.id)||r.event_id!==event||r.identity_id!==identity||!["REGISTERED","CANCELLED"].includes(r.state)||typeof r.registered_at!=="string")throw new Error("LIVE_REGISTRATION_INVALID");
 exactInstant(r.registered_at);
 return r;
}
export function requireLiveRegistration(raw:unknown,event:string,identity:string):LiveRegistration{
 const value=receipt(raw,event,identity) as LiveRegistration;
 if(!["PUBLISHED","LIVE","COMPLETED","CANCELLED"].includes(value.event_state??""))throw new Error("LIVE_REGISTRATION_INVALID");
 value.notices=requireLiveEventNotices(value.notices);
 requireParticipantAttendance(value.attendance);
 if(value.notices.some(n=>(n.purpose==="LIVE_EVENT_REGISTERED"||n.purpose==="LIVE_EVENT_REMINDER")&&(value.event_state==="CANCELLED"||value.state!=="REGISTERED")))throw new Error("LIVE_REGISTRATION_INVALID");
 return value;
}
function currentScope(value:FreeRegistrationScope,event:string,identity:string):LiveRegistration|null{
 if(value.identity!==identity)throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
 return value.registration===null?null:requireLiveRegistration(value.registration,event,identity);
}
function verifiesOutcome(value:Receipt,previous:LiveRegistration|null,method:FreeRegistrationOperation):boolean{
 if(method==="unregister")return previous!==null&&value.state==="CANCELLED"&&value.id===previous.id&&compareInstant(value.registered_at,previous.registered_at)===0;
 return value.state==="REGISTERED"&&(previous===null||(value.id===previous.id&&compareInstant(value.registered_at,previous.registered_at)>0));
}
/** Explicit action is tied to the displayed signed owner and episode.
 * A lost acknowledgement permits a current GET only, never another POST.
 * Success describes current state, not the causal identity of a lost write. */
export async function changeFreeRegistration(event:string,selected:FreeRegistrationScope,method:FreeRegistrationOperation,current:()=>boolean,read:()=>Promise<FreeRegistrationScope>,post:(headers:Record<string,string>)=>Promise<unknown>):Promise<LiveRegistration>{
 const identity=selected.identity;
 if(!current()||!validLiveSeatID(event)||!validLiveSeatID(identity))throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
 if(!selected.conditional)throw new Error("LIVE_REGISTRATION_CONDITIONAL_UNAVAILABLE");
 const previous=currentScope(selected,event,identity);
 if(method==="unregister"?previous?.state!=="REGISTERED":previous!==null&&previous.state!=="CANCELLED")throw new Error("LIVE_REGISTRATION_INVALID");
 const latestScope=await read();
 if(!latestScope.conditional)throw new Error("LIVE_REGISTRATION_CONDITIONAL_UNAVAILABLE");
 const latest=currentScope(latestScope,event,identity);
 if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
 if(previous===null?latest!==null:(!latest||latest.id!==previous.id||latest.state!==previous.state||compareInstant(latest.registered_at,previous.registered_at)!==0))throw new Error("LIVE_REGISTRATION_CHANGED");
 const headers:Record<string,string>={"X-Live-Identity":identity,"X-Live-Registration":previous?.id??"ABSENT",...(previous?{"X-Live-Registered-At":previous.registered_at}:{})};
 let acknowledged:Receipt|undefined;
 let raw:unknown,received=false;
 try{raw=await post(headers);received=true;}
 catch(error){
  if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  const status=(error as {status?:unknown}|null)?.status;
  if(typeof status==="number"&&status<500)throw error;
 }
 if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
 if(received){
  acknowledged=receipt(raw,event,identity);
  if(!verifiesOutcome(acknowledged,previous,method))throw new Error("LIVE_REGISTRATION_RECEIPT_INVALID");
 }
 const confirmedScope=await read();
 if(!confirmedScope.conditional)throw new Error("LIVE_REGISTRATION_CONDITIONAL_UNAVAILABLE");
 const result=currentScope(confirmedScope,event,identity);
 if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
 if(!result||!verifiesOutcome(result,previous,method)||method==="registrations"&&!["PUBLISHED","LIVE"].includes(result.event_state??"")||
    acknowledged&&(acknowledged.id!==result.id||compareInstant(acknowledged.registered_at,result.registered_at)!==0))throw new Error("LIVE_REGISTRATION_UNCONFIRMED");
 return result;
}
