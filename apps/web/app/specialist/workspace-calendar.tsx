"use client";

import BookingReschedulePanel from "../../src/booking-reschedule-panel";
import {useCallback,useEffect,useMemo,useRef,useState} from "react";
import FinanceStatusView from "../../src/finance-status";
import {SchedulePolicyEditor} from "./schedule-policy";

type Offer = {id:string;topic_id:string;state:string};
type Entry = {slot_id:string;editable?:boolean;bookable?:boolean;priority?:boolean;availability?:string;booking_id?:string;order_id?:string;booking_state?:string;consultation_state?:string;starts_at:string;ends_at:string;topic_id?:string};
const topics:Record<string,string>={anxiety:"Тревога и стресс",sleep:"Сон",relationships:"Отношения",career:"Карьера"};
function isEntry(value:unknown):value is Entry {
 if(!value||typeof value!=="object")return false;
 const entry=value as Partial<Entry>;
 if(typeof entry.slot_id!=="string"||!entry.slot_id.trim()
    ||typeof entry.starts_at!=="string"||typeof entry.ends_at!=="string")return false;
 const start=Date.parse(entry.starts_at),end=Date.parse(entry.ends_at);
 return Number.isFinite(start)&&Number.isFinite(end)&&start<end
   &&[entry.booking_id,entry.order_id,entry.booking_state,entry.consultation_state,entry.topic_id,entry.availability]
     .every(field=>field===undefined||typeof field==="string")
   &&[entry.editable,entry.bookable,entry.priority].every(field=>field===undefined||typeof field==="boolean");
}
function monthRange(month:string){
 const [year,part]=month.split("-").map(Number);
 const from=new Date(year,part-1,1);
 const until=new Date(year,part,1);
 return {from:from.toISOString(),until:until.toISOString()};
}
function state(entry:Entry){
 if(entry.consultation_state==="COMPLETED")return "Консультация завершена";
 if(entry.consultation_state==="TECHNICAL_FAILURE")return "Техническая проблема";
 if(entry.booking_state==="COMPLETED")return "Запись завершена; результат уточняется";
 if(entry.booking_state==="CONFIRMED")return "Запись подтверждена";
 if(entry.booking_id)return "Запись: "+entry.booking_state;
 return ({BOOKABLE:"Доступно для записи",RESERVED:"Зарезервировано",BOOKED:"Занято",CLOSED:"Время закрыто",UNAVAILABLE:"Недоступно для записи"} as Record<string,string>)[entry.availability??""]??"Доступность не подтверждена";
}
function dateLabel(value:string){return new Intl.DateTimeFormat("ru-RU",{dateStyle:"medium",timeStyle:"short"}).format(new Date(value));}
function localDay(value:string){
 const date=new Date(value);
 if(!Number.isFinite(date.getTime()))return "";
 const year=date.getFullYear(),month=String(date.getMonth()+1).padStart(2,"0"),day=String(date.getDate()).padStart(2,"0");
 return `${year}-${month}-${day}`;
}
function localDateTime(value:string){
 const date=new Date(value);
 return `${localDay(value)}T${String(date.getHours()).padStart(2,"0")}:${String(date.getMinutes()).padStart(2,"0")}:${String(date.getSeconds()).padStart(2,"0")}`;
}
function localMonth(){const now=new Date();return `${now.getFullYear()}-${String(now.getMonth()+1).padStart(2,"0")}`;}
function validMonth(value:string){return /^(20[2-9][0-9])-((0[1-9])|(1[0-2]))$/.test(value);}
export function SpecialistWorkspaceCalendar({overview=false,onOpenCalendar,onOpenGrowth}:{overview?:boolean;onOpenCalendar?:()=>void;onOpenGrowth?:()=>void}={}){
 const [month,setMonth]=useState(localMonth);
 const [items,setItems]=useState<Entry[]>([]);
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
 const savingRef=useRef(false);
 const fetchEntries=useCallback(async(signal?:AbortSignal)=>{
  const request=++requestRef.current;
  if(!validMonth(month)){setError("Выберите корректный месяц.");setLoading(false);return;}
  setLoading(true);setError("");
  try{
   const range=monthRange(month);
   const params=new URLSearchParams(range);
   const response=await fetch(`/v1/specialist/workspace?${params}`,{cache:"no-store",credentials:"include",signal});
   if(!response.ok)throw new Error(response.status===401?"Войдите в кабинет специалиста.":"Не удалось загрузить календарь и записи.");
   const entries=(await response.json() as {entries?:unknown}|null)?.entries;
   if(!Array.isArray(entries)||!entries.every(isEntry))throw new Error("Сервер не подтвердил список записей.");
   if(!signal?.aborted&&request===requestRef.current)setItems(entries);
  }catch(e){if(!signal?.aborted&&request===requestRef.current){setError(e instanceof Error?e.message:"Ошибка загрузки.");setItems([]);}}
  finally{if(!signal?.aborted&&request===requestRef.current)setLoading(false);}
 },[month]);
 useEffect(()=>{const controller=new AbortController();void fetchEntries(controller.signal);return()=>controller.abort();},[fetchEntries]);
 async function openCreate(){
  if(savingRef.current)return;
  savingRef.current=true;setSaving(true);setMutationError("");
  try{
   const response=await fetch("/v1/specialist/offers",{cache:"no-store",credentials:"include"});
   if(!response.ok)throw new Error("Не удалось получить услуги.");
   const data=await response.json() as {offers:Offer[]};
   const active=(data.offers??[]).filter(o=>o.state==="ACTIVE");
   if(!active.length)throw new Error("Сначала создайте действующее предложение в разделе «Услуги и цены».");
   setOffers(active);setOfferID(active[0].id);setEditing(null);setNewStart("");setNewEnd("");setCreating(true);
  }catch(e){setMutationError(e instanceof Error?e.message:"Ошибка загрузки услуг.");}
  finally{savingRef.current=false;setSaving(false);}
 }
 async function createSlot(){
  if(savingRef.current)return;
  savingRef.current=true;setSaving(true);setMutationError("");
  try{
   const start=new Date(newStart),end=new Date(newEnd);
   if(!offerID||!Number.isFinite(start.getTime())||!Number.isFinite(end.getTime())||end<=start||start.getTime()<=Date.now()+900000||end.getTime()-start.getTime()>14400000)throw new Error("Выберите услугу, будущее время и длительность до четырёх часов.");
   const response=await fetch(`/v1/specialist/offers/${encodeURIComponent(offerID)}/slots`,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json"},body:JSON.stringify({starts_at:start.toISOString(),ends_at:end.toISOString()})});
   if(!response.ok)throw new Error(response.status===409?"Время пересекается с существующим слотом или услуга недоступна.":"Не удалось создать свободное время.");
   setCreating(false);
   const target=localDay(start.toISOString()).slice(0,7);
   if(target!==month)setMonth(target);else await fetchEntries();
  }catch(e){setMutationError(e instanceof Error?e.message:"Ошибка создания.");}
  finally{savingRef.current=false;setSaving(false);}
 }
 async function changeSlot(entry:Entry,remove:boolean){
  if(savingRef.current)return;
  if(remove&&!window.confirm("Удалить свободное время?"))return;
  savingRef.current=true;setSaving(true);setMutationError("");
  try{
   const start=new Date(newStart),end=new Date(newEnd);
   if(!remove&&(!Number.isFinite(start.getTime())||!Number.isFinite(end.getTime())||end<=start))throw new Error("Укажите корректные начало и окончание.");
   const response=await fetch(`/v1/specialist/slots/${encodeURIComponent(entry.slot_id)}`,{method:remove?"DELETE":"PATCH",credentials:"include",headers:{"Content-Type":"application/json"},body:remove?undefined:JSON.stringify({starts_at:start.toISOString(),ends_at:end.toISOString()})});
   if(!response.ok)throw new Error(response.status===409?"Слот занят или имеет историю. Изменение запрещено.":"Не удалось изменить расписание.");
   setEditing(null);await fetchEntries();
  }catch(e){setMutationError(e instanceof Error?e.message:"Ошибка изменения.");}
  finally{savingRef.current=false;setSaving(false);}
 }
 const booked=useMemo(()=>items.filter(e=>Boolean(e.booking_id)),[items]);
 const completed=booked.filter(e=>e.consultation_state==="COMPLETED");
 const upcoming=booked.filter(e=>e.booking_state==="CONFIRMED"&&e.consultation_state!=="COMPLETED"&&new Date(e.ends_at).getTime()>=Date.now());
 const pending=booked.filter(e=>e.consultation_state!=="COMPLETED"&&(e.booking_state==="HELD"||e.booking_state==="PENDING_PAYMENT"));
 const history=booked.filter(e=>!completed.includes(e)&&!upcoming.includes(e)&&!pending.includes(e));
 const byDay=useMemo(()=>items.reduce<Record<string,Entry[]>>((all,e)=>{
  const day=localDay(e.starts_at);if(day)(all[day]??=[]).push(e);return all;
 },{}),[items]);
 const availabilityKnown=items.every(e=>typeof e.bookable==="boolean"&&["BOOKABLE","RESERVED","BOOKED","UNAVAILABLE","CLOSED"].includes(e.availability??"")&&e.bookable===(e.availability==="BOOKABLE"));
 const available=Array.from(new Map(items.filter(e=>e.bookable===true&&e.availability==="BOOKABLE").map(e=>[e.slot_id,e])).values());
 const first=new Date(month+"-01T12:00:00");
 const offset=(first.getDay()+6)%7;
 const days=new Date(first.getFullYear(),first.getMonth()+1,0).getDate();
 return <section className="panel" id="specialist-calendar" aria-label="Календарь и записи специалиста">
  <h2>{overview?"Оперативный обзор":"Мои записи и календарь"}</h2>
  {!overview&&<SchedulePolicyEditor onSaved={()=>void fetchEntries()}/> }
  <p>Данные из APGIC. История завершения определяется подтверждённым состоянием консультации, а не наступлением даты.</p>
  <label htmlFor="specialist-calendar-month">Месяц</label>{" "}
  <input type="month" id="specialist-calendar-month" value={month} disabled={saving} onChange={e=>{setEditing(null);setCreating(false);setMutationError("");setMonth(e.target.value);}} min="2020-01" max="2099-12"/>
  {" "}<button type="button" disabled={loading||saving} onClick={()=>void fetchEntries()}>Обновить</button>
  {loading?<p role="status">Загрузка расписания…</p>:null}
  {error?<p role="alert">{error}</p>:null}
  {!loading&&!error?<div>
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
   {history.length>0?<ul>{history.map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {state(e)} · {(e.booking_state==="CONFIRMED"||e.booking_state==="COMPLETED")&&<a href={`/specialist/consultations/${encodeURIComponent(e.booking_id!)}`}>Проверить состояние</a>}{e.order_id&&<FinanceStatusView orderID={e.order_id}/>}</li>)}</ul>:<p>Нет.</p>}
   {!overview&&<>
   <h3>Доступно для платной записи ({availabilityKnown?available.length:"нет данных"})</h3>{availabilityKnown&&available.length>0&&<ul>{available.map(e=><li key={e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id}{e.priority&&" · Предпочтительное время"}</li>)}</ul>}
   <h3>Редактируемое время ({items.filter(e=>!e.booking_id&&e.editable).length})</h3>
   <button type="button" disabled={saving||creating} onClick={()=>void openCreate()}>Добавить свободное время</button>
   {creating?<form onSubmit={e=>{e.preventDefault();void createSlot();}}><h4>Новое свободное время</h4><label>Услуга <select required value={offerID} onChange={e=>setOfferID(e.target.value)}>{offers.map(o=><option key={o.id} value={o.id}>{topics[o.topic_id]??o.topic_id} · {o.id}</option>)}</select></label><label>Начало <input required type="datetime-local" value={newStart} onChange={e=>setNewStart(e.target.value)}/></label><label>Окончание <input required type="datetime-local" value={newEnd} onChange={e=>setNewEnd(e.target.value)}/></label><button disabled={saving} type="submit">Создать</button><button disabled={saving} type="button" onClick={()=>setCreating(false)}>Отмена</button></form>:null}
   {mutationError?<p role="alert">{mutationError}</p>:null}
   <ul>{items.filter(e=>!e.booking_id&&e.editable).map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id} · {state(e)}{e.editable?<>{" "}<button disabled={saving} onClick={()=>{setCreating(false);setEditing(e);setNewStart(localDateTime(e.starts_at));setNewEnd(localDateTime(e.ends_at));setMutationError("");}}>Изменить</button>{" "}<button disabled={saving||creating} onClick={()=>void changeSlot(e,true)}>Удалить</button></>:null}</li>)}</ul>
   {items.some(e=>!e.booking_id&&!e.editable)?<><h3>Время без записи, недоступное для изменения</h3><ul>{items.filter(e=>!e.booking_id&&!e.editable).map(e=><li key={e.booking_id??e.slot_id}>{dateLabel(e.starts_at)} · {topics[e.topic_id??""]??e.topic_id} · {state(e)}</li>)}</ul></>:null}
   {editing?<form onSubmit={e=>{e.preventDefault();void changeSlot(editing,false);}}><h4>Изменить свободное время</h4><label>Начало <input required step={1} type="datetime-local" value={newStart} onChange={e=>setNewStart(e.target.value)}/></label><label>Окончание <input required step={1} type="datetime-local" value={newEnd} onChange={e=>setNewEnd(e.target.value)}/></label><button disabled={saving} type="submit">Сохранить</button><button disabled={saving} type="button" onClick={()=>setEditing(null)}>Отмена</button></form>:null}
   </>}
  </div>:null}
 </section>;
}
