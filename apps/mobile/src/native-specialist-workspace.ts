import {listAuthorizedWorkspaces} from "./mobile-workspace-client.ts";
import {rescheduleJSON,type RescheduleSession} from "./booking-reschedule-client.ts";
import {parseSpecialistWorkspace,specialistMonthRange,validSpecialistBookingID,specialistConsultationMayInspect,type SpecialistWorkspaceView} from "../../../packages/contracts/src/specialist-workspace.ts";
import {readConsultationReadiness,type ConsultationReadiness} from "./consultation-journey-client.ts";
import {calendarMonth,calendarMonthRange} from "../../../packages/contracts/src/specialist-calendar.ts";
import {nativeReadSchedulePolicy} from "./native-specialist-availability-client.ts";
async function readNativeSpecialistOwner(s:RescheduleSession,current:()=>boolean,send:typeof fetch=fetch){
 if(!current())throw Error("WORKSPACE_CONTEXT_CHANGED");
 const list=await listAuthorizedWorkspaces({...s,request:(url,init)=>send(url,{...init,cache:"no-store"})});
 if(!current())throw Error("WORKSPACE_CONTEXT_CHANGED");
 const specialists=list.filter(w=>w.kind==="SPECIALIST");
 if(specialists.length!==1||!validSpecialistBookingID(specialists[0].identity_id)||specialists[0].tenant_id!==specialists[0].identity_id)throw Error("Требуется подтверждённый кабинет специалиста.");
 return specialists[0].identity_id;
}
type CalendarBoundWorkspace=SpecialistWorkspaceView&{calendar_timezone?:string;calendar_month?:string};
async function readWorkspace(s:RescheduleSession,month:string|undefined,current:()=>boolean,expected?:string,send:typeof fetch=fetch,calendar=false):Promise<CalendarBoundWorkspace>{
 const identity=await readNativeSpecialistOwner(s,current,send);
 if(expected!==undefined&&expected!==identity)throw Error("WORKSPACE_CONTEXT_CHANGED");
 const policy=calendar?await nativeReadSchedulePolicy(s,identity,current,send):null,zone=policy?.timezone??"UTC";
 const target=month??calendarMonth(zone);
 const range=calendar?calendarMonthRange(target,zone):specialistMonthRange(target),path="/v1/specialist/workspace?"+new URLSearchParams(range);
 const view=parseSpecialistWorkspace(await rescheduleJSON(s,path,{headers:{"X-Specialist-Workspace-Identity":identity}},current,send),range,identity);
 if(await readNativeSpecialistOwner(s,current,send)!==identity||!current())throw Error("WORKSPACE_CONTEXT_CHANGED");
 if(calendar){const freshPolicy=await nativeReadSchedulePolicy(s,identity,current,send);if((freshPolicy?.timezone??"UTC")!==zone||!current())throw Error("WORKSPACE_CONTEXT_CHANGED");return {...view,calendar_timezone:zone,calendar_month:target};}
 return view;
}
async function inspectWorkspace(s:RescheduleSession,month:string,bookingID:string,expectedIdentity:string,current:()=>boolean,send:typeof fetch=fetch,calendar=false):Promise<{view:CalendarBoundWorkspace;readiness:ConsultationReadiness}>{
 const view=await readWorkspace(s,month,current,expectedIdentity,send,calendar);
 const entry=view.entries.find(e=>e.booking_id===bookingID);
 if(!entry||!specialistConsultationMayInspect(entry))throw Error("Запись больше недоступна.");
 const ready=await readConsultationReadiness({...s,expectedIdentity},bookingID,send);
 if(!current()||ready.role!=="SPECIALIST"||ready.booking_state!==entry.booking_state||(ready.consultation_state??"")!==(entry.consultation_state??"")||Date.parse(ready.closes_at)!==Date.parse(entry.ends_at)||Date.parse(ready.opens_at)!==Date.parse(entry.starts_at)-15*60000||await readNativeSpecialistOwner(s,current,send)!==expectedIdentity||!current())throw Error("WORKSPACE_CONTEXT_CHANGED");
 return {view,readiness:ready};
}


async function bounded<T>(current:()=>boolean,send:typeof fetch,op:(alive:()=>boolean,transport:typeof fetch)=>Promise<T>,timeout=8000){
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 const alive=()=>current()&&!controller.signal.aborted;
 const transport:typeof fetch=(url,init)=>{if(!alive())throw Error("WORKSPACE_CONTEXT_CHANGED");return send(url,{...init,signal:controller.signal,cache:"no-store",redirect:"error"});};
 try{
  return await Promise.race([op(alive,transport),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("WORKSPACE_TIMEOUT"));},timeout);})]);
 }finally{if(timer!==undefined)clearTimeout(timer);controller.abort();}
}
export function readNativeSpecialistWorkspace(s:RescheduleSession,month:string,current:()=>boolean,expected?:string,send:typeof fetch=fetch,timeoutMS=8000){
 return bounded(current,send,(alive,transport)=>readWorkspace(s,month,alive,expected,transport),timeoutMS);
}
export function inspectNativeSpecialistConsultation(s:RescheduleSession,month:string,bookingID:string,expectedIdentity:string,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000){
 return bounded(current,send,(alive,transport)=>inspectWorkspace(s,month,bookingID,expectedIdentity,alive,transport),timeoutMS);
}

/** Specialist-zone calendar variant of the existing signed workspace/inspection owner. */
export function readNativeSpecialistCalendarOwner(s:RescheduleSession,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000){
 return bounded(current,send,(alive,transport)=>readNativeSpecialistOwner(s,alive,transport),timeoutMS);
}
export function readNativeSpecialistCalendarWorkspace(s:RescheduleSession,month:string|undefined,current:()=>boolean,expected?:string,send:typeof fetch=fetch,timeoutMS=8000){
 return bounded(current,send,(alive,transport)=>readWorkspace(s,month,alive,expected,transport,true),timeoutMS);
}
export function inspectNativeSpecialistCalendarConsultation(s:RescheduleSession,month:string,bookingID:string,expectedIdentity:string,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000){
 return bounded(current,send,(alive,transport)=>inspectWorkspace(s,month,bookingID,expectedIdentity,alive,transport,true),timeoutMS);
}
