import {requireParticipantAttendance,participantAttendanceLine} from "./live-event-participant-attendance.ts";
import type {FreeLiveRegistrationHistory,FreeLiveRegistrationItem} from "./generated/apgic-v1";
import {requireLiveEventNotices,liveEventNoticeLine} from "./live-event-notices.ts";
import {validLiveSeatID} from "./live-event-seat.ts";
export function freeLiveHistoryPath(after=""){
 const query=new URLSearchParams({limit:"20"});
 if(after){if(!validLiveSeatID(after))throw new Error("LIVE_FREE_HISTORY_INVALID");query.set("after",after)}
 return "/v1/live-events/me/registrations?"+query;
}
const timestamp=(v:unknown)=>typeof v==="string"&&Number.isFinite(Date.parse(v));
export function requireFreeLiveRegistrationHistory(raw:unknown,expected:string,limit=20):FreeLiveRegistrationHistory{
 const invalid=()=>new Error("LIVE_FREE_HISTORY_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const page=raw as Partial<FreeLiveRegistrationHistory>;
 if(!validLiveSeatID(page.identity_id??""))throw invalid();
 if(page.identity_id!==expected)throw new Error("LIVE_FREE_HISTORY_SESSION_CHANGED");
 if(!timestamp(page.observed_at)||!Array.isArray(page.items)||page.items.length>limit)throw invalid();
 const ids=new Set<string>();
 for(const item of page.items){
  if(!item||Object.keys(item).some(k=>!["id","event_id","title","starts_at","ends_at","event_state","registration_state","registered_at","notices","attendance"].includes(k))||!validLiveSeatID(item.id)||ids.has(item.id)||!validLiveSeatID(item.event_id)||typeof item.title!=="string"||!item.title
   ||!timestamp(item.starts_at)||!timestamp(item.ends_at)||Date.parse(item.starts_at)>=Date.parse(item.ends_at)||!timestamp(item.registered_at)
   ||!["PUBLISHED","LIVE","COMPLETED","CANCELLED"].includes(item.event_state)||!["REGISTERED","CANCELLED"].includes(item.registration_state))throw invalid();
  requireParticipantAttendance(item.attendance);
  const notices=requireLiveEventNotices(item.notices);
  if(notices.some(n=>n.purpose.startsWith("LIVE_EVENT_REFUND_")||(n.purpose==="LIVE_EVENT_CANCELLED"&&item.event_state!=="CANCELLED")
   ||((n.purpose==="LIVE_EVENT_REGISTERED"||n.purpose==="LIVE_EVENT_REMINDER")&&(item.event_state==="CANCELLED"||item.registration_state!=="REGISTERED"))))throw invalid();
  ids.add(item.id);
 }
 if(page.next_cursor!==undefined&&(!validLiveSeatID(page.next_cursor)||page.items.length!==limit||page.next_cursor!==page.items.at(-1)?.id))throw invalid();
 return page as FreeLiveRegistrationHistory;
}
export function freeLiveRegistrationLines(item:FreeLiveRegistrationItem):string[]{
 const state=item.event_state==="CANCELLED"?"Мероприятие отменено. Доступ закрыт.":item.event_state==="COMPLETED"?"Мероприятие завершено.":item.registration_state==="CANCELLED"?"Вы отменили регистрацию.":"Вы зарегистрированы. Вход проверяется отдельно.";
 return [state,participantAttendanceLine(item.attendance),...requireLiveEventNotices(item.notices).map(liveEventNoticeLine)];
}
export function freeLiveMayRequestEntry(item:FreeLiveRegistrationItem):boolean{
 return item.registration_state==="REGISTERED"&&["PUBLISHED","LIVE"].includes(item.event_state);
}
/** An upcoming, still-published free registration can be withdrawn by its owner.
 * The canonical conditional mutation independently enforces the server clock. */
export function freeLiveMayCancel(item:FreeLiveRegistrationItem,now=Date.now()):boolean{
 return item.registration_state==="REGISTERED"&&item.event_state==="PUBLISHED"&&Number.isFinite(now)&&Date.parse(item.starts_at)>now;
}
/** A cancelled upcoming free episode may be explicitly re-registered. The
 * existing conditional registration owner independently checks time/capacity. */
export function freeLiveMayReregister(item:FreeLiveRegistrationItem,now=Date.now()):boolean{
 return item.registration_state==="CANCELLED"&&item.event_state==="PUBLISHED"&&Number.isFinite(now)&&Date.parse(item.starts_at)>now;
}
export function freeLiveDetailsPath(item:FreeLiveRegistrationItem):string{
 if(!validLiveSeatID(item.event_id))throw new Error("LIVE_FREE_HISTORY_INVALID");
 return "/live-events/"+encodeURIComponent(item.event_id);
}
