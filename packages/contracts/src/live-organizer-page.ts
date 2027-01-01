import type {LiveOrganizerAttendance,LiveOrganizerAttendanceSync,LiveOrganizerDraftInput,LiveOrganizerEvent} from "./generated/apgic-v1.ts";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
export const organizerPageLimit=50;
export type OrganizerPosition={after:string;previous:string[];selected:string};
export type OrganizerEventIdentity={id:string;organization_id:string;starts_at:string};
export type OrganizerPage<T>={identity_id:string;organization_id:string;events:T[];page_limit:number;next_cursor?:string};
export const firstOrganizerPosition=():OrganizerPosition=>({after:"",previous:[],selected:""});
export function organizerPagePath(organization:string,position:OrganizerPosition=firstOrganizerPosition()){
 if(!uuid.test(organization)||(position.after&&!uuid.test(position.after))||(position.selected&&!uuid.test(position.selected))||(position.after&&position.selected))throw Error("Некорректная страница мероприятий.");
 const query=new URLSearchParams({limit:String(organizerPageLimit)});
 if(position.after)query.set("after",position.after);if(position.selected)query.set("selected",position.selected);
 return "/v1/organizations/"+encodeURIComponent(organization)+"/live-events/owner-v1?"+query;
}
export function requireOrganizerPage<T extends OrganizerEventIdentity>(data:unknown,organization:string,expected?:string,selected=""):OrganizerPage<T>{
 const row=data as OrganizerPage<T>|null;
 if(!row||!uuid.test(row.identity_id)||row.organization_id!==organization||(expected&&row.identity_id!==expected)||row.page_limit!==organizerPageLimit||!Array.isArray(row.events)||row.events.length>organizerPageLimit)throw Error("Владелец и страница мероприятий не подтверждены.");
 const seen=new Set<string>();let previous:T|undefined;
 for(const event of row.events){
  if(!event||!uuid.test(event.id)||event.organization_id!==organization||seen.has(event.id)||!Number.isFinite(Date.parse(event.starts_at))||previous&&(Date.parse(previous.starts_at)<Date.parse(event.starts_at)||previous.starts_at===event.starts_at&&previous.id>=event.id))throw Error("Список мероприятий не подтверждён.");
  previous=event;seen.add(event.id);
 }
 if(selected&&(row.events.length!==1||row.events[0].id!==selected||row.next_cursor!==undefined))throw Error("Выбранное мероприятие не подтверждено.");
 if(row.next_cursor!==undefined&&(row.events.length!==organizerPageLimit||row.next_cursor!==row.events.at(-1)?.id))throw Error("Продолжение списка не подтверждено.");
 return row;
}

// A draft is confirmed only when its saved fields match the exact submitted
// request and the same selected event has been read from the signed organizer.
export function requireOrganizerCreatedDraft<T extends LiveOrganizerEvent>(data:unknown,input:LiveOrganizerDraftInput,organization:string,expectedID?:string):T{
 const row=data as T|null;
 if(!row||!uuid.test(row.id)||row.organization_id!==organization||(expectedID&&row.id!==expectedID)||row.state!=="DRAFT"||
 row.title!==input.title.trim()||row.description!==(input.description??"").trim()||row.format!==input.format||
 !Number.isFinite(Date.parse(input.starts_at))||!Number.isFinite(Date.parse(input.ends_at))||
 Date.parse(row.starts_at)!==Date.parse(input.starts_at)||Date.parse(row.ends_at)!==Date.parse(input.ends_at)||
 row.capacity!==input.capacity||row.price_minor!==input.price_minor||row.currency!==input.currency||(row.product_id??"")!==(input.product_id??""))throw Error("Сохранение точного черновика не подтверждено.");
 return row;
}

// A confirmed free-event episode is local APGIC business state, not proof of
// an actual media session. The immutable event ID and time range bind recovery
// to the same event; a different/successor state never substitutes for the target.
export type OrganizerLifecycleEvent=OrganizerEventIdentity&{ends_at:string;price_minor:number;state:string};
const freeTargets:Record<string,string>={publish:"PUBLISHED",start:"LIVE",complete:"COMPLETED",cancel:"CANCELLED"};
export function freeOrganizerTarget(event:OrganizerLifecycleEvent,action:string):string|undefined{
 if(event.price_minor!==0)return undefined;
 if(action==="cancel"&&["DRAFT","PUBLISHED","LIVE"].includes(event.state))return freeTargets.cancel;
 if(action==="publish"&&event.state==="DRAFT"||action==="start"&&event.state==="PUBLISHED"||action==="complete"&&event.state==="LIVE")return freeTargets[action];
}
export function uncertainOrganizerTransition(error:unknown):boolean{
 const status=(error as {status?:number}|null)?.status;
 return status===undefined||status===408||status>=500&&status<=599;
}
export function requireFreeOrganizerTransition<T extends OrganizerLifecycleEvent>(data:unknown,event:T,target:string):T{
 const row=data as T|null;
 if(!row||row.id!==event.id||row.organization_id!==event.organization_id||row.price_minor!==0||row.state!==target||
 !Number.isFinite(Date.parse(event.starts_at))||!Number.isFinite(Date.parse(event.ends_at))||
 Date.parse(row.starts_at)!==Date.parse(event.starts_at)||Date.parse(row.ends_at)!==Date.parse(event.ends_at))throw Error("Новое состояние этого мероприятия не подтверждено.");
 return row;
}
export function readFreeOrganizerTransition<T extends OrganizerLifecycleEvent>(data:unknown,event:T,identity:string,target:string):T{
 if(!uuid.test(identity)||event.price_minor!==0)throw Error("Владелец и мероприятие не подтверждены.");
 const page=requireOrganizerPage<T>(data,event.organization_id,identity,event.id);
 return requireFreeOrganizerTransition(page.events[0],event,target);
}

// Read the actual server evidence; older releases never supplied a historical
// denominator. Do not divide historical media evidence by live registrations.
const count=(value:unknown):value is number=>typeof value==="number"&&Number.isSafeInteger(value)&&value>=0;
export function requireOrganizerAttendance(raw:unknown,event:string):LiveOrganizerAttendance{
 const row=raw as LiveOrganizerAttendance|null;
 if(!row||row.event_id!==event||!uuid.test(event)||![row.registered,row.joined_participants,row.provider_join_facts,row.provider_leave_facts,row.media_ready_observations,row.total_connected_seconds].every(count)||
 typeof row.verified_evidence!=="boolean"||row.verified_evidence!==(row.media_ready_observations>0)||row.verified_evidence!==(row.joined_participants>0)||row.joined_participants>row.media_ready_observations||
 row.registration_history_count!==undefined&&(!count(row.registration_history_count)||row.registration_history_count<row.registered||row.registration_history_count<row.joined_participants))throw Error("Посещаемость мероприятия не подтверждена.");
 return row;
}
export function organizerAttendanceLines(row:LiveOrganizerAttendance):string[]{
 const evidence=row.verified_evidence?"Участие подтверждено медиасервисом: "+row.joined_participants+".":row.provider_join_facts>0?"Есть только подтверждённые события подключения: "+row.provider_join_facts+". Участие медиасервисом не подтверждено.":"Подтверждённых данных об участии пока нет.";
 const lines=[evidence,"Текущих не отменённых регистраций: "+row.registered+"."];
 if(row.registration_history_count!==undefined)lines.push("Всего зарегистрировавшихся (сохранённые записи): "+row.registration_history_count+".");
 else lines.push("Историческое число зарегистрировавшихся не предоставлено сервером.");
 return lines;
}
export function requireOrganizerAttendanceSync(raw:unknown):LiveOrganizerAttendanceSync{
 const row=raw as LiveOrganizerAttendanceSync|null;
 if(!row||!count(row.registered)||!count(row.provider_verified_attendees)||row.provider_verified_attendees>row.registered)throw Error("Ответ медиасервиса не подтверждён.");
 return row;
}
