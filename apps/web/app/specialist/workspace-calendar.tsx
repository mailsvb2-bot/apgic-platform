"use client";

import BookingReschedulePanel from "../../src/booking-reschedule-panel";
import {useCallback,useEffect,useMemo,useRef,useState} from "react";
import FinanceStatusView from "../../src/finance-status";
import {SchedulePolicyEditor} from "./schedule-policy";
import {specialistWorkspaceGroups,specialistWorkspaceEntryState as state,specialistConsultationMayInspect} from "../../../../packages/contracts/src/specialist-workspace";
import {SPECIALIST_SCHEDULE_IDENTITY_HEADER as OWNER_HEADER,calendarMonth,calendarDay,calendarLocalDateTime,calendarDateLabel,calendarMonthRange,calendarLocalISO,calendarExactRange,validCalendarMonth,parseSchedulePolicy,parseCalendarWorkspace,parseCalendarOffers,exactCurrentSlot,conditionalScheduleSlotRequest,schedulePolicySame,scheduleMutationAcknowledged,scheduleCreateMutationAcknowledged,scheduleMutationDefinitive,ScheduleConflict,type CalendarEntry as Entry,type CalendarOffer as Offer,type SchedulePolicy} from "../../../../packages/contracts/src/specialist-calendar";

const topics:Record<string,string>={anxiety:"Тревога и стресс",sleep:"Сон",relationships:"Отношения",career:"Карьера"};
export function SpecialistWorkspaceCalendar({overview=false,onOpenCalendar,onOpenGrowth,preferredOffer=""}:{overview?:boolean;onOpenCalendar?:()=>void;onOpenGrowth?:()=>void;preferredOffer?:string}={}){
 const [month,setMonth]=useState(()=>calendarMonth("UTC"));
 const [zone,setZone]=useState<string|null>(null);
 const [identity,setIdentity]=useState<string|null>(null);
 const sessionEpoch=useRef(0),expectedOwner=useRef<string|null>(null),zoneMemory=useRef<string|null>(null),monthMemory=useRef(month);
 monthMemory.current=month;
 const [ownerRevision,setOwnerRevision]=useState(0);
 const observedPolicy=useRef<SchedulePolicy|null|undefined>(undefined);
 const [items,setItems]=useState<Entry[]>([]);
 const [entriesScope,setEntriesScope]=useState<string|null>(null);
 const currentScope=identity&&zone?JSON.stringify([identity,zone,month]):null;
 const [error,setError]=useState("");
 const [loading,setLoading]=useState(true);
 const requestRef=useRef(0);
 const [offers,setOffers]=useState<Offer[]>([]);
 const [offerID,setOfferID]=useState("");
 const [creating,setCreating]=useState(false);
 const [editing,setEditing]=useState<Entry|null>(null);
 const [newStart,setNewStart]=useState("");
 const [newEnd,setNewEnd]=useState("");
 const [saving,setSaving]=useState(false);
 const [mutationError,setMutationError]=useState("");
 const [mutationMessage,setMutationMessage]=useState("");
 const savingRef=useRef(false);
 const dateLabel=(value:string)=>calendarDateLabel(value,zone??"UTC");
 const localDay=(value:string)=>calendarDay(value,zone??"UTC");
 const localDateTime=(value:string)=>calendarLocalDateTime(value,zone??"UTC");
 const WORKSPACE_HEADER="X-Specialist-Workspace-Identity";
 const readEntries=async(range:{from:string;until:string},owner:string,signal?:AbortSignal)=>{
  const response=await fetch("/v1/specialist/workspace?"+new URLSearchParams(range),{cache:"no-store",credentials:"include",headers:{[WORKSPACE_HEADER]:owner},signal});
  if(!response.ok)throw Error(response.status===401||response.status===403?"Сессия специалиста изменилась.":"Не удалось загрузить календарь и записи.");
  const view=parseCalendarWorkspace(await response.json(),range,owner);if(!view)throw Error("Сервер не подтвердил владельца расписания.");
  return view.entries;
 };
 useEffect(()=>{
  let controller:AbortController|undefined;
  const invalidate=(forget=false)=>{
   controller?.abort();requestRef.current++;sessionEpoch.current++;observedPolicy.current=undefined;
   if(forget){expectedOwner.current=null;zoneMemory.current=null;}
   setIdentity(null);setZone(null);setItems([]);setEntriesScope(null);setOffers([]);setOfferID("");setCreating(false);setEditing(null);setNewStart("");setNewEnd("");setSaving(false);savingRef.current=false;setMutationError("");setMutationMessage("");setLoading(false);setError("");
  };
  const loadOwner=(forget=false)=>{
   invalidate(forget);
   if(document.visibilityState!=="visible")return;
   controller=new AbortController();const signal=controller.signal,generation=sessionEpoch.current,expected=expectedOwner.current??undefined;
   setLoading(true);
   void (async()=>{
    try{
     const response=await fetch("/v1/specialist/schedule-policy",{cache:"no-store",credentials:"include",headers:expected?{[OWNER_HEADER]:expected}:undefined,signal});
     if(!response.ok){if((response.status===401||response.status===403)&&generation===sessionEpoch.current)expectedOwner.current=null;throw Error("Не удалось подтвердить сессию и часовой пояс специалиста.");}
     const view=parseSchedulePolicy(await response.json(),expected);if(!view)throw Error("Сервер не подтвердил настройки специалиста.");
     if(!signal.aborted&&generation===sessionEpoch.current){const nextZone=view.policy?.timezone??"UTC",target=zoneMemory.current===nextZone?monthMemory.current:calendarMonth(nextZone);expectedOwner.current=view.identity_id;observedPolicy.current=view.policy;zoneMemory.current=nextZone;monthMemory.current=target;setZone(nextZone);setIdentity(view.identity_id);setMonth(target);}
    }catch(cause){if(!signal.aborted&&generation===sessionEpoch.current){setError(cause instanceof Error?cause.message:"Ошибка загрузки.");setLoading(false);}}
   })();
  };
  const visible=()=>{if(document.visibilityState==="visible")loadOwner();else invalidate();};
  const hide=()=>invalidate();
  const session=()=>loadOwner(true);
  loadOwner();
  document.addEventListener("visibilitychange",visible);window.addEventListener("pagehide",hide);window.addEventListener("apgic:client-session-established",session);
  return()=>{sessionEpoch.current++;requestRef.current++;controller?.abort();document.removeEventListener("visibilitychange",visible);window.removeEventListener("pagehide",hide);window.removeEventListener("apgic:client-session-established",session);};
 },[ownerRevision]);
 const fetchEntries=useCallback(async(signal?:AbortSignal)=>{
  if(!zone||!identity||observedPolicy.current===undefined)return;
  const request=++requestRef.current,generation=sessionEpoch.current;
  const current=()=>!signal?.aborted&&request===requestRef.current&&generation===sessionEpoch.current;
  if(!validCalendarMonth(month)){setError("Выберите корректный месяц.");setLoading(false);return;}
  setLoading(true);setError("");
  try{
   const range=calendarMonthRange(month,zone);
   const response=await fetch("/v1/specialist/workspace?"+new URLSearchParams(range),{cache:"no-store",credentials:"include",headers:{[WORKSPACE_HEADER]:identity},signal});
   if(!response.ok){if((response.status===401||response.status===403)&&current()){expectedOwner.current=null;zoneMemory.current=null;setIdentity(null);setZone(null);}throw Error(response.status===401||response.status===403?"Сессия специалиста изменилась.":"Не удалось загрузить календарь и записи.");}
   const view=parseCalendarWorkspace(await response.json(),range,identity);if(!view)throw Error("Сервер не подтвердил список записей.");
   if(current()){setItems(view.entries);setEntriesScope(JSON.stringify([identity,zone,month]));}
  }catch(e){if(current()){setError(e instanceof Error?e.message:"Ошибка загрузки.");setItems([]);setEntriesScope(null);setCreating(false);setEditing(null);}}
  finally{if(current())setLoading(false);}
 },[month,zone,identity]);
 useEffect(()=>{const controller=new AbortController();void fetchEntries(controller.signal);return()=>{requestRef.current++;controller.abort();};},[fetchEntries]);
 const policyOwnerEpoch=sessionEpoch.current;
 const policyOwnerCurrent=()=>identity!==null&&expectedOwner.current===identity&&sessionEpoch.current===policyOwnerEpoch&&document.visibilityState==="visible";
 const unconfirmedPolicy=()=>{
  if(!policyOwnerCurrent())return;
  requestRef.current++;observedPolicy.current=undefined;setLoading(false);
  setItems([]);setEntriesScope(null);setOffers([]);setOfferID("");
  setCreating(false);setEditing(null);setNewStart("");setNewEnd("");setMutationError("");setMutationMessage("");
 };
 const afterPolicy=(policy:SchedulePolicy|null)=>{
  if(!policyOwnerCurrent())return;
  observedPolicy.current=policy;const nextZone=policy?.timezone??"UTC";
  setCreating(false);setEditing(null);setMutationError("");setMutationMessage("");
  if(nextZone!==zone){zoneMemory.current=nextZone;const target=calendarMonth(nextZone);monthMemory.current=target;setZone(nextZone);setMonth(target);setItems([]);setEntriesScope(null);}else void fetchEntries();
 };
 async function confirmZone(owner:string,expectedZone:string){
  const res=await fetch("/v1/specialist/schedule-policy",{cache:"no-store",credentials:"include",headers:{[OWNER_HEADER]:owner}});
  if(res.status===401||res.status===403)throw Error("Сессия специалиста изменилась.");
  const confirmed=res.ok?parseSchedulePolicy(await res.json(),owner):null;
  if(!confirmed)throw Error("Сессия специалиста изменилась.");
  const expected=observedPolicy.current;
  if(expected===undefined||(confirmed.policy?.timezone??"UTC")!==expectedZone||!schedulePolicySame(confirmed.policy,expected))throw new ScheduleConflict();
  return expected;
 }
 function mutationFailure(cause:unknown,fallback:string,current:()=>boolean){
  if(!current())return;
  if(cause instanceof Error&&cause.message==="Сессия специалиста изменилась."){
   sessionEpoch.current++;requestRef.current++;expectedOwner.current=null;zoneMemory.current=null;savingRef.current=false;setSaving(false);setIdentity(null);setZone(null);setItems([]);setEntriesScope(null);setOffers([]);setOfferID("");setCreating(false);setEditing(null);setNewStart("");setNewEnd("");setMutationError("");setMutationMessage("");setLoading(false);setError("Кабинет изменился. Обновите записи.");return;
  }
  if(cause instanceof ScheduleConflict){
   // A concurrent page response must not restore rows under a policy the
   // canonical mutation has just rejected. Require fresh owner/policy read.
   requestRef.current++;observedPolicy.current=undefined;setLoading(false);
   setItems([]);setEntriesScope(null);setOffers([]);setOfferID("");
   setCreating(false);setEditing(null);setNewStart("");setNewEnd("");
  }
  setMutationError(cause instanceof Error?cause.message:fallback);
 }
 async function openCreate(){
  if(loading||savingRef.current||!identity||!zone||observedPolicy.current===undefined)return;
  const owner=identity,generation=sessionEpoch.current,current=()=>generation===sessionEpoch.current;
  savingRef.current=true;setSaving(true);setMutationError("");setMutationMessage("");
  try{
   await confirmZone(owner,zone);if(!current())return;
   const response=await fetch("/v1/specialist/offers",{cache:"no-store",credentials:"include",headers:{[OWNER_HEADER]:owner}});
   if(response.status===401||response.status===403)throw Error("Сессия специалиста изменилась.");
   const offers=response.ok?parseCalendarOffers(await response.json()):null;
   if(!offers)throw Error("Не удалось получить услуги.");
   const active=offers.filter(o=>o.state==="ACTIVE");
   if(!active.length)throw Error("Сначала создайте действующее предложение в разделе «Услуги и цены».");
   if(preferredOffer&&!active.some(o=>o.id===preferredOffer))throw Error("Выбранное предложение больше не активно. Вернитесь в «Услуги и цены» или откройте расписание заново.");
   if(current()){setOffers(active);setOfferID(active.some(o=>o.id===preferredOffer)?preferredOffer:active[0].id);setEditing(null);setNewStart("");setNewEnd("");setCreating(true);}
  }catch(e){mutationFailure(e,"Ошибка загрузки услуг.",current);}
  finally{if(current()){savingRef.current=false;setSaving(false);}}
 }
 async function createSlot(){
  if(loading||savingRef.current||!identity||!zone||observedPolicy.current===undefined)return;
  const owner=identity,calendarZone=zone,generation=sessionEpoch.current,current=()=>generation===sessionEpoch.current;
  savingRef.current=true;setSaving(true);setMutationError("");setMutationMessage("");
  try{
   const start=calendarLocalISO(newStart,calendarZone),end=calendarLocalISO(newEnd,calendarZone);
   if(!offerID||Date.parse(end)<=Date.parse(start)||Date.parse(start)<=Date.now()+900000||Date.parse(end)-Date.parse(start)>14400000)throw Error("Выберите услугу, будущее время и длительность до четырёх часов.");
   const policy=await confirmZone(owner,calendarZone);if(!current())return;
   let acknowledgement=false;
   const mutation=conditionalScheduleSlotRequest(policy,offerID,start,end);
   try{
    const response=await fetch(mutation.path,{method:mutation.method,credentials:"include",redirect:"error",headers:{"Content-Type":"application/json",[OWNER_HEADER]:owner},body:JSON.stringify(mutation.body)});
    acknowledgement=await scheduleCreateMutationAcknowledged(response);
   }catch(cause){if(scheduleMutationDefinitive(cause))throw cause;}
   if(!current())return;
   const snapshot=await readEntries(calendarExactRange(start),owner),actual=exactCurrentSlot(snapshot,offerID,start,end);
   if(!actual?.slot_created_at)throw Error("Создание не подтверждено повторным чтением. Проверьте расписание перед повтором.");
   await confirmZone(owner,calendarZone);
   if(!current())return;
   setMutationMessage(acknowledgement?"Точное свободное время сохранено и проверено.":"Точный слот уже существует в текущем расписании; исходный ответ не подтверждён.");
   setCreating(false);
   const target=calendarDay(start,calendarZone).slice(0,7);
   if(target!==month)setMonth(target);else await fetchEntries();
  }catch(e){mutationFailure(e,"Ошибка создания.",current);}
  finally{if(current()){savingRef.current=false;setSaving(false);}}
 }
 async function changeSlot(entry:Entry,remove:boolean){
  if(loading||savingRef.current||!identity||!zone||observedPolicy.current===undefined||!entry.editable||!entry.offer_id||!entry.slot_created_at)return;
  if(remove&&!window.confirm("Удалить свободное время?"))return;
  const owner=identity,calendarZone=zone,generation=sessionEpoch.current,current=()=>generation===sessionEpoch.current;
  savingRef.current=true;setSaving(true);setMutationError("");setMutationMessage("");
  try{
   const start=remove?entry.starts_at:calendarLocalISO(newStart,calendarZone);
   const end=remove?entry.ends_at:calendarLocalISO(newEnd,calendarZone);
   if(!remove&&(!(Date.parse(end)>Date.parse(start))||Date.parse(start)<=Date.now()+900000||Date.parse(end)-Date.parse(start)>14400000))throw Error("Укажите будущее время и длительность до четырёх часов.");
   if(!remove&&Date.parse(start)===Date.parse(entry.starts_at)&&Date.parse(end)===Date.parse(entry.ends_at)){setEditing(null);return;}
   const policy=await confirmZone(owner,calendarZone);if(!current())return;
   let acknowledgement=false;
   const mutation=conditionalScheduleSlotRequest(policy,entry.offer_id,start,end,entry,remove);
   try{
    const res=await fetch(mutation.path,{method:mutation.method,credentials:"include",redirect:"error",headers:{"Content-Type":"application/json",[OWNER_HEADER]:owner},body:JSON.stringify(mutation.body)});
    acknowledgement=scheduleMutationAcknowledged(res);
   }catch(cause){if(scheduleMutationDefinitive(cause))throw cause;}
   if(!current())return;
   const before=await readEntries(calendarExactRange(entry.starts_at),owner);
   const old=before.find(e=>e.slot_id===entry.slot_id);
   if(remove){
    if(old)throw Error("Слот занят или имеет историю. Удаление не подтверждено.");
   }else{
    const after=Date.parse(start)===Date.parse(entry.starts_at)?before:await readEntries(calendarExactRange(start),owner);
    const actual=exactCurrentSlot(after,entry.offer_id,start,end);
    if(!actual?.slot_created_at||actual.slot_created_at===entry.slot_created_at||(old&&old.slot_id!==actual.slot_id))throw Error("Изменение не подтверждено; слот занят, имеет историю или время пересекается.");
   }
   await confirmZone(owner,calendarZone);if(!current())return;
   setMutationMessage(acknowledgement?(remove?"Удаление проверено":"Новое время сохранено и проверено"):(remove?"Слот отсутствует в текущем расписании; исходный ответ не подтверждён.":"Точное новое время существует в расписании; исходный ответ не подтверждён."));
   setEditing(null);
   const target=calendarDay(start,calendarZone).slice(0,7);
   if(!remove&&target!==month)setMonth(target);else await fetchEntries();
  }catch(e){mutationFailure(e,"Ошибка изменения.",current);}
  finally{if(current()){savingRef.current=false;setSaving(false);}}
 }
 const {completed,upcoming,pending,history}=specialistWorkspaceGroups(items);
 const byDay=useMemo(()=>items.reduce<Record<string,Entry[]>>((all,e)=>{
  const day=localDay(e.starts_at);if(day)(all[day]??=[]).push(e);return all;
 },{}),[items]);
 const availabilityKnown=items.every(e=>typeof e.bookable==="boolean"&&["BOOKABLE","RESERVED","BOOKED","UNAVAILABLE","CLOSED"].includes(e.availability??"")&&e.bookable===(e.availability==="BOOKABLE"));
 const available=Array.from(new Map(items.filter(e=>e.bookable===true&&e.availability==="BOOKABLE").map(e=>[e.slot_id,e])).values());
 const first=new Date(month+"-01T12:00:00Z");
 const offset=(first.getUTCDay()+6)%7;
 const days=new Date(Date.UTC(first.getUTCFullYear(),first.getUTCMonth()+1,0)).getUTCDate();
 const scopeVerified=!!currentScope&&entriesScope===currentScope&&!error;
 return <section className="panel" id="specialist-calendar" aria-label="Календарь и записи специалиста">
  <h2>{overview?"Оперативный обзор":"Мои записи и календарь"}</h2>
  {!overview&&identity&&<SchedulePolicyEditor key={identity} expectedIdentity={identity} onSaved={afterPolicy} onUnconfirmed={unconfirmedPolicy}/>}
  {zone&&<p>Часовой пояс рабочего календаря: <strong>{zone}</strong>. При отсутствии сохранённой политики используется UTC.</p>}
  <p>Данные из APGIC. История завершения определяется подтверждённым состоянием консультации, а не наступлением даты.</p>
  <label htmlFor="specialist-calendar-month">Месяц</label>{" "}
  <input type="month" id="specialist-calendar-month" value={month} disabled={saving||!identity||!zone||observedPolicy.current===undefined} onChange={e=>{setEditing(null);setCreating(false);setMutationError("");setMonth(e.target.value);}} min="2020-01" max="2099-12"/>
  {" "}<button type="button" disabled={loading||saving} onClick={()=>setOwnerRevision(v=>v+1)}>Обновить</button>
  {loading?<p role="status">Загрузка расписания…</p>:null}
  {error?<p role="alert">{error}</p>:null}
  {scopeVerified?<div>
   {overview&&<section aria-label="Показатели практики за выбранный месяц"><dl className="practice-summary"><div><dt>Предстоящие подтверждённые записи</dt><dd>{upcoming.length}</dd></div><div><dt>Завершённые консультации</dt><dd>{completed.length}</dd></div><div><dt>Записи ожидают подтверждения</dt><dd>{pending.length}</dd></div><div><dt>Доступно для платной записи</dt><dd>{availabilityKnown?available.length:"Нет данных"}</dd></div></dl><p>Это наблюдаемые данные календаря, а не прогноз дохода или оценка спроса.</p><h3>Следующие действия</h3>{availabilityKnown&&available.length===0&&<p>Нет подтверждённых доступных слотов в выбранном месяце. Проверьте публикацию, услуги и расписание.</p>}<div className="practice-actions"><button type="button" onClick={onOpenCalendar}>Управлять расписанием</button><button type="button" onClick={onOpenGrowth}>Посмотреть рыночные возможности</button></div>{upcoming.length>0&&<p>Следующая запись: {dateLabel(upcoming[0].starts_at)}. <a href={`/specialist/consultations/${encodeURIComponent(upcoming[0].booking_id!)}`}>Открыть запись</a></p>}</section>}
   {!overview&&<>
   <div style={{display:"grid",gridTemplateColumns:"repeat(7,minmax(0,1fr))",gap:"4px",marginTop:"16px"}}>
    {["Пн","Вт","Ср","Чт","Пт","Сб","Вс"].map(d=><strong key={d} style={{textAlign:"center"}}>{d}</strong>)}
    {Array.from({length:offset},(_,i)=><span key={"blank"+i}/>)}
    {Array.from({length:days},(_,i)=>{
     const date=month+"-"+String(i+1).padStart(2,"0");
     const entries=byDay[date]??[];
     return <div key={date} style={{border:"1px solid var(--line, #ccc)",borderRadius:"8px",padding:"8px 4px",minHeight:"60px",textAlign:"center"}}>
      <strong>{i+1}</strong>
      {entries.length>0?<p style={{fontSize:"0.8em"}}>{entries.filter(e=>e.booking_id).length} зап. / {new Set(entries.map(e=>e.slot_id)).size} сл.</p>:null}
     </div>;
    })}
   </div>
   </>}
   <h3>Предстоящие записи ({upcoming.length})</h3>
   {upcoming.length===0?<p>Подтверждённых предстоящих записей за этот месяц пока нет.</p>:<ul>{upcoming.map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id} · {state(e)} · <a href={`/specialist/consultations/${encodeURIComponent(e.booking_id!)}`}>Открыть консультацию</a>{e.booking_id&&<BookingReschedulePanel bookingID={e.booking_id} labelContext={topics[e.topic_id??""]??e.topic_id} startsAt={e.starts_at} endsAt={e.ends_at} onSessionLost={()=>void fetchEntries()} onUnavailable={()=>void fetchEntries()} onChanged={(appointment,focusInPanel)=>{if(focusInPanel)document.getElementById("specialist-calendar-month")?.focus();const target=localDay(appointment.starts_at).slice(0,7);if(target!==month)setMonth(target);else void fetchEntries();}}/>}{e.order_id&&<FinanceStatusView orderID={e.order_id}/>}</li>)}</ul>}
   <h3>Завершённые консультации ({completed.length})</h3>
   {completed.length===0?<p>Завершённых консультаций за этот месяц пока нет.</p>:<ul>{completed.map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id} · {state(e)} · <a href={`/specialist/consultations/${encodeURIComponent(e.booking_id!)}`}>История встречи</a>{e.order_id&&<FinanceStatusView orderID={e.order_id}/>}</li>)}</ul>}
   <h3>Ожидают подтверждения ({pending.length})</h3>
   {pending.length?<ul>{pending.map(e=><li key={e.booking_id}>{dateLabel(e.starts_at)} · {state(e)}{e.order_id&&<FinanceStatusView orderID={e.order_id}/>}</li>)}</ul>:<p>Нет.</p>}
   <h3>Другие записи и история ({history.length})</h3>
   {history.length>0?<ul>{history.map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {state(e)} · {specialistConsultationMayInspect(e)&&<a href={`/specialist/consultations/${encodeURIComponent(e.booking_id!)}`}>Проверить состояние</a>}{e.order_id&&<FinanceStatusView orderID={e.order_id}/>}</li>)}</ul>:<p>Нет.</p>}
   {!overview&&<>
   <h3>Доступно для платной записи ({availabilityKnown?available.length:"нет данных"})</h3>{availabilityKnown&&available.length>0&&<ul>{available.map(e=><li key={e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id}{e.priority&&" · Предпочтительное время"}</li>)}</ul>}
   <h3>Редактируемое время ({items.filter(e=>!e.booking_id&&e.editable&&e.offer_id&&e.slot_created_at).length})</h3>
   <button type="button" disabled={loading||saving||creating||!zone||!identity||observedPolicy.current===undefined} onClick={()=>void openCreate()}>Добавить свободное время</button>
   {creating?<form onSubmit={e=>{e.preventDefault();void createSlot();}}><h4>Новое свободное время</h4><label>Услуга <select required value={offerID} onChange={e=>setOfferID(e.target.value)}>{offers.map(o=><option key={o.id} value={o.id}>{topics[o.topic_id]??o.topic_id} · {o.id}</option>)}</select></label><label>Начало <input required type="datetime-local" value={newStart} onChange={e=>setNewStart(e.target.value)}/></label><label>Окончание <input required type="datetime-local" value={newEnd} onChange={e=>setNewEnd(e.target.value)}/></label><button disabled={loading||saving} type="submit">Создать</button><button disabled={loading||saving} type="button" onClick={()=>setCreating(false)}>Отмена</button></form>:null}
   {mutationMessage?<p role="status">{mutationMessage}</p>:null}
   <ul>{items.filter(e=>!e.booking_id&&e.editable&&e.offer_id&&e.slot_created_at).map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id} · {state(e)}{e.editable?<>{" "}<button disabled={loading||saving} onClick={()=>{setCreating(false);setEditing(e);setNewStart(localDateTime(e.starts_at));setNewEnd(localDateTime(e.ends_at));setMutationError("");}}>Изменить</button>{" "}<button disabled={loading||saving||creating} onClick={()=>void changeSlot(e,true)}>Удалить</button></>:null}</li>)}</ul>
   {items.some(e=>!e.booking_id&&(!e.editable||!e.offer_id||!e.slot_created_at))?<><h3>Время без записи, недоступное для изменения</h3><ul>{items.filter(e=>!e.booking_id&&(!e.editable||!e.offer_id||!e.slot_created_at)).map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id} · {state(e)}</li>)}</ul></>:null}
   {editing?<form onSubmit={e=>{e.preventDefault();void changeSlot(editing,false);}}><h4>Изменить свободное время</h4><label>Начало <input required step={1} type="datetime-local" value={newStart} onChange={e=>setNewStart(e.target.value)}/></label><label>Окончание <input required step={1} type="datetime-local" value={newEnd} onChange={e=>setNewEnd(e.target.value)}/></label><button disabled={loading||saving} type="submit">Сохранить</button><button disabled={loading||saving} type="button" onClick={()=>setEditing(null)}>Отмена</button></form>:null}
   </>}
  </div>:null}
  {/* A rejected policy invalidates the calendar rows, not the current
      owner's safe error and blocked control. Never display this after an
      identity/scope transition which clears identity and mutation state. */}
  {!overview&&identity&&zone&&mutationError?<p role="alert">{mutationError}</p>:null}
  {!overview&&identity&&zone&&!scopeVerified&&!loading?<>
   <p id="specialist-calendar-unverified-reason">Расписание не подтверждено. Нажмите «Обновить», чтобы снова открыть изменение свободного времени.</p>
   <button type="button" disabled aria-describedby="specialist-calendar-unverified-reason">Добавить свободное время</button>
  </>:null}
 </section>;
}
