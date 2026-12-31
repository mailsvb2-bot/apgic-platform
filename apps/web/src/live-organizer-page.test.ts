import test from "node:test";
import assert from "node:assert/strict";
import {organizerPagePath,requireOrganizerPage,firstOrganizerPosition,freeOrganizerTarget,uncertainOrganizerTransition,requireFreeOrganizerTransition,readFreeOrganizerTransition,requireOrganizerAttendance,organizerAttendanceLines,requireOrganizerAttendanceSync,requireOrganizerCreatedDraft} from "../../../packages/contracts/src/live-organizer-page.ts";
const owner="10000000-0000-0000-0000-000000000001",org="20000000-0000-0000-0000-000000000001",other="20000000-0000-0000-0000-000000000002";
const events=Array.from({length:50},(_,i)=>({id:"30000000-0000-0000-0000-"+String(i+1).padStart(12,"0"),organization_id:org,starts_at:"2030-01-01T10:00:00Z"}));
const page={identity_id:owner,organization_id:org,page_limit:50,events,next_cursor:events[49].id};
test("organizer continuation requires exact owner, marker, stable ordering and last visible cursor",()=>{
 assert.equal(requireOrganizerPage(page,org,owner).next_cursor,events[49].id);
 assert.throws(()=>requireOrganizerPage({...page,page_limit:undefined},org,owner));
 assert.throws(()=>requireOrganizerPage({...page,identity_id:other},org,owner));
 assert.throws(()=>requireOrganizerPage({...page,events:[...events.slice(0,49),{...events[49],organization_id:other}]},org,owner));
 assert.throws(()=>requireOrganizerPage({...page,events:[...events].reverse()},org,owner));
 assert.throws(()=>requireOrganizerPage({...page,next_cursor:events[0].id},org,owner));
 assert.match(organizerPagePath(org,{after:events[49].id,previous:[""],selected:""}),/limit=50&after=/);
});
test("organizer exact selected card rejects extra or wrong event and old unpaged response",()=>{
 const selected={...page,events:[events[49]],next_cursor:undefined};
 assert.equal(requireOrganizerPage(selected,org,owner,events[49].id).events[0].id,events[49].id);
 assert.throws(()=>requireOrganizerPage(selected,org,owner,events[0].id));
 assert.throws(()=>requireOrganizerPage(page,org,owner,events[49].id));
 assert.throws(()=>organizerPagePath(org,{after:events[0].id,previous:[],selected:events[49].id}));
 assert.match(organizerPagePath(org,firstOrganizerPosition()),/\?limit=50$/);
});

test("free organizer lifecycle binds exact signed episode and rejects every different outcome",()=>{
 const event={...events[0],ends_at:"2030-01-01T11:00:00Z",state:"DRAFT",price_minor:0};
 assert.equal(freeOrganizerTarget(event,"publish"),"PUBLISHED");
 assert.equal(freeOrganizerTarget({...event,state:"PUBLISHED"},"start"),"LIVE");
 assert.equal(freeOrganizerTarget({...event,state:"LIVE"},"complete"),"COMPLETED");
 assert.equal(freeOrganizerTarget({...event,state:"LIVE"},"cancel"),"CANCELLED");
 assert.equal(freeOrganizerTarget({...event,state:"COMPLETED"},"cancel"),undefined);
 assert.equal(freeOrganizerTarget({...event,price_minor:500},"publish"),undefined);
 const result={...event,state:"PUBLISHED"};
 const exact={identity_id:owner,organization_id:org,page_limit:50,events:[result]};
 assert.equal(readFreeOrganizerTransition(exact,event,owner,"PUBLISHED"),result);
 for(const wrong of [{...result,id:events[2].id},{...result,state:"LIVE"},{...result,price_minor:500},{...result,ends_at:"2030-01-01T12:00:00Z"},{...result,starts_at:"2030-01-02T10:00:00Z"},{...result,organization_id:other}]){
  assert.throws(()=>readFreeOrganizerTransition({...exact,events:[wrong]},event,owner,"PUBLISHED"));
  assert.throws(()=>requireFreeOrganizerTransition(wrong,event,"PUBLISHED"));
 }
 assert.throws(()=>readFreeOrganizerTransition({...exact,identity_id:other},event,owner,"PUBLISHED"));
 assert.throws(()=>readFreeOrganizerTransition({...exact,events:[result,result]},event,owner,"PUBLISHED"));
 assert.throws(()=>readFreeOrganizerTransition({...exact,page_limit:undefined},event,owner,"PUBLISHED"));
 assert.throws(()=>readFreeOrganizerTransition(exact,event,"","PUBLISHED"));
 for(const status of [400,401,403,404,409,422])assert.equal(uncertainOrganizerTransition({status}),false);
 for(const status of [408,500,502,503,504,undefined])assert.equal(uncertainOrganizerTransition({status}),true);
});

test("owner attendance never divides historical media evidence by current active registrations",()=>{
 const record={event_id:events[0].id,registered:0,registration_history_count:1,joined_participants:1,media_ready_observations:1,total_connected_seconds:15,provider_join_facts:0,provider_leave_facts:0,verified_evidence:true};
 assert.deepEqual(organizerAttendanceLines(requireOrganizerAttendance(record,record.event_id)),["Участие подтверждено медиасервисом: 1.","Текущих не отменённых регистраций: 0.","Всего зарегистрировавшихся (сохранённые записи): 1."]);
 const {registration_history_count,...older}=record;
 assert.match(organizerAttendanceLines(requireOrganizerAttendance(older,record.event_id)).join(" "),/Историческое число зарегистрировавшихся не предоставлено/);
 for(const wrong of [{...record,event_id:events[1].id},{...record,registration_history_count:0},{...record,registration_history_count:-1},{...record,joined_participants:2},{...record,verified_evidence:false},{...record,registered:"0"}])assert.throws(()=>requireOrganizerAttendance(wrong,record.event_id));
 const transport={...record,registered:1,joined_participants:0,media_ready_observations:0,total_connected_seconds:0,provider_join_facts:1,verified_evidence:false};
 assert.match(organizerAttendanceLines(requireOrganizerAttendance(transport,record.event_id))[0],/только подтверждённые события подключения: 1.*Участие медиасервисом не подтверждено/);
 const unknown={...transport,provider_join_facts:0};
 assert.equal(organizerAttendanceLines(requireOrganizerAttendance(unknown,record.event_id))[0],"Подтверждённых данных об участии пока нет.");
 assert.throws(()=>requireOrganizerAttendanceSync({registered:0,provider_verified_attendees:1}));
 assert.equal(requireOrganizerAttendanceSync({registered:2,provider_verified_attendees:1}).provider_verified_attendees,1);
});


test("draft receipt binds normalized exact fields and canonical selected ID",()=>{
 const input={title:"  Synthetic draft  ",description:" details ",format:"GROUP" as const,starts_at:"2030-01-01T10:00:00Z",ends_at:"2030-01-01T11:00:00Z",capacity:25,currency:"RUB" as const,price_minor:0};
 const stored={...input,title:input.title.trim(),description:input.description.trim(),organization_id:org,id:events[0].id,state:"DRAFT"};
 assert.equal(requireOrganizerCreatedDraft(stored,input,org,stored.id),stored);
 for(const row of [{...stored,title:"Different draft"},{...stored,description:"changed"},{...stored,capacity:26},{...stored,ends_at:"2030-01-01T12:00:00Z"},{...stored,state:"PUBLISHED"}])assert.throws(()=>requireOrganizerCreatedDraft(row,input,org,stored.id));
});
