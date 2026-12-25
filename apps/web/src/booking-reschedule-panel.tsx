"use client";
import {useEffect,useId,useRef,useState} from "react";
import {useAsyncControlFocus} from "./use-async-control-focus";
import {BookingCalendarExportLink} from "./booking-calendar-export";
import {localMinuteToISO,parseRescheduleRequest,parseRescheduleSnapshot,rescheduleAppointmentChanged,rescheduleLabels,type RescheduleRequest,type RescheduleSnapshot,type RescheduleAppointment} from "../../../packages/contracts/src/booking-reschedule-request";

export default function BookingReschedulePanel({bookingID,startsAt,endsAt,labelContext,onChanged,onSessionLost,onUnavailable}:{bookingID:string;startsAt:string;endsAt:string;labelContext?:string;onChanged:(appointment:RescheduleAppointment,focusInPanel?:boolean)=>void;onSessionLost?:()=>void;onUnavailable?:(bookingID:string)=>void}){
 const [open,setOpen]=useState(false),[snapshot,setSnapshot]=useState<RescheduleSnapshot|null>(null),[time,setTime]=useState(""),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const focus=useAsyncControlFocus(busy),sectionID=useId();
 const generation=useRef(0),working=useRef(false),retry=useRef<{time:string;key:string}|null>(null);
 const parent=useRef({startsAt,endsAt,onChanged,onSessionLost,onUnavailable});parent.current={startsAt,endsAt,onChanged,onSessionLost,onUnavailable};
 useEffect(()=>{focus.clear();generation.current++;working.current=false;retry.current=null;setSnapshot(null);setBusy(false);setOpen(false);setError("");setTime("");return()=>{generation.current++;};},[bookingID]);
 const path="/v1/bookings/"+encodeURIComponent(bookingID)+"/reschedule-requests";
 const format=(s:string)=>new Date(s).toLocaleString("ru-RU");
 const rows=snapshot?.requests??[];
 const incoming=rows.filter(q=>q.state==="PENDING"&&!q.mine).length;
 const active=snapshot?.booking.state==="CONFIRMED"&&Date.parse(snapshot.booking.starts_at)>Date.now()+15*60000;

 const context=[labelContext,format(startsAt)].filter(Boolean).join(" · ");
 const label=(action:string)=>action+": "+context;
 const rowLabel=(action:string,row:RescheduleRequest)=>label(action)+"; "+format(row.original_start)+" → "+format(row.proposed_start);
 function apply(value:RescheduleSnapshot){
  focus.capture();setSnapshot(value);setError("");
  const p=parent.current;
  if(rescheduleAppointmentChanged(value,p.startsAt,p.endsAt))p.onChanged(value.booking,focus.needsFallback());
 }
 function unavailable(reason:unknown){
  focus.capture();setSnapshot(null);
  if(reason==="SESSION"||reason==="NOT_FOUND"){
   focus.clear();generation.current++;working.current=false;setOpen(false);setBusy(false);retry.current=null;
   if(reason==="SESSION")parent.current.onSessionLost?.();
   // 404 can also be a foreign booking after an account switch. Revalidate
   // the parent owner without destructively remounting an unchanged view.
   else parent.current.onUnavailable?.(bookingID);
  }
  setError(reason==="SESSION"?"Сессия истекла.":reason==="NOT_FOUND"?"Запись больше недоступна.":"Не удалось проверить актуальное время записи. Обновите предложения.");
 }
 async function request(url:string,current:()=>boolean,init:RequestInit={}){
  const res=await fetch(url,{...init,credentials:"include",cache:"no-store"});
  if(!current())return null;
  if(res.status===401||res.status===403){unavailable("SESSION");throw new Error("Сессия истекла.");}
  if(res.status===404){unavailable("NOT_FOUND");throw new Error("Запись больше недоступна.");}
  if(!res.ok)throw new Error(res.status===409?"Время недоступно или запись уже изменилась.":"Не удалось выполнить действие.");
  return res.json();
 }
 async function refresh(current:()=>boolean,signal?:AbortSignal){
  try{
   const value=await request(path,current,{signal});if(!current())return null;
   const confirmed=parseRescheduleSnapshot(value,bookingID);
   if(current())apply(confirmed);
   return confirmed;
  }catch(e){if(current())unavailable(e);throw e;}
 }
 useEffect(()=>{
  let alive=true;const controller=new AbortController();
  const poll=async()=>{
   if(working.current)return;
   const epoch=++generation.current,current=()=>alive&&epoch===generation.current;
   try{await refresh(current,controller.signal);}catch{/* stale rows are already removed */}
  };
  void poll();const timer=window.setInterval(()=>{if(document.visibilityState==="visible")void poll();},60000);
  const resumed=()=>{if(document.visibilityState==="visible")void poll();};
  document.addEventListener("visibilitychange",resumed);
  return()=>{alive=false;controller.abort();window.clearInterval(timer);document.removeEventListener("visibilitychange",resumed);};
 },[bookingID,path]);
 async function run(operation:(current:()=>boolean)=>Promise<void>){
  if(working.current)return;working.current=true;const epoch=++generation.current;const current=()=>epoch===generation.current;
  focus.capture();setBusy(true);setError("");
  try{await operation(current);}catch(e){if(current())setError(e instanceof Error?e.message:"Не удалось выполнить действие.");}
  finally{if(current()){working.current=false;setBusy(false);}}
 }
 function propose(){
  if(!active)return;
  void run(async current=>{
   const start=localMinuteToISO(time);
   if(retry.current?.time!==start)retry.current={time:start,key:crypto.randomUUID()};
   const value=parseRescheduleRequest(await request(path,current,{method:"POST",headers:{"Content-Type":"application/json","Idempotency-Key":retry.current.key},body:JSON.stringify({proposed_start:start})}),bookingID);
   if(!current())return;if(Date.parse(value.proposed_start)!==Date.parse(start)||!value.mine)throw new Error("Предложение не подтверждено.");
   retry.current=null;setTime("");await refresh(current);
  });
 }
 function decide(row:RescheduleRequest,decision:string){
  if(!active)return;
  void run(async current=>{
   let problem:unknown=null;
   try{
    const value=parseRescheduleRequest(await request(path+"/"+encodeURIComponent(row.id)+"/decision",current,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({decision})}),bookingID);
    if(!current())return;
    if(value.id!==row.id||value.state!==decision||Date.parse(value.proposed_start)!==Date.parse(row.proposed_start))throw new Error("Решение не подтверждено.");
   }catch(e){problem=e;}
   if(!current())return;
   const readback=await refresh(current);
   if(!current())return;
   const result=readback?.requests.find(q=>q.id===row.id);
   if(result?.state!==decision||Date.parse(result.proposed_start)!==Date.parse(row.proposed_start))throw problem??new Error("Решение пока не подтверждено сервером.");
   // An accepted receipt may be historical after another move. The refresh
   // already delivered the canonical current appointment, not this receipt.
  });
 }
 return <div className="consultation-reschedule" ref={element=>{focus.scope.current=element;}}>
  <button ref={focus.fallback} type="button" aria-expanded={open} aria-controls={open?sectionID:undefined} aria-label={label(open?"Скрыть предложения":"Перенести консультацию / предложения")} disabled={busy} onClick={()=>{if(open)setOpen(false);else{setOpen(true);void run(async current=>{await refresh(current);});}}}>{open?"Скрыть предложения":"Перенести консультацию / предложения"}</button>{incoming>0&&<strong role="status"> На согласование: {incoming}</strong>}
  {snapshot?.booking.state==="CONFIRMED"&&Date.parse(snapshot.booking.ends_at)>Date.now()&&<p><BookingCalendarExportLink bookingID={bookingID}/></p>}
  {!open&&error&&<p role="status">{error}</p>}
  {open&&<section id={sectionID} aria-label={label("Согласование переноса консультации")}>
  {snapshot?<p role="status">Текущая запись: {format(snapshot.booking.starts_at)} — {format(snapshot.booking.ends_at)}. {snapshot.booking.state==="CONFIRMED"?"Подтверждена.":"Перенос недоступен."}</p>:<p>Актуальное время записи не подтверждено.</p>}
  <p>Выберите новую дату и время по часовому поясу вашего устройства. Пока другая сторона не согласится, запись и оплата не меняются. Перенос возможен до начала встречи с защитным интервалом 15 минут; чужие записи защищены.</p>
  <form onSubmit={e=>{e.preventDefault();propose();}}><label>Новая дата и время <input aria-label={label("Новая дата и время")} required type="datetime-local" step={60} value={time} onChange={e=>setTime(e.target.value)}/></label>
   <button aria-label={label("Предложить перенос")} disabled={busy||!active} type="submit">Предложить перенос</button>
  </form>
  <button type="button" aria-label={label("Обновить предложения")} disabled={busy} onClick={()=>void run(async current=>{await refresh(current);})}>Обновить предложения</button>
  {busy&&<p role="status">Проверяем…</p>}{error&&<p role="alert">{error}</p>}
  {rows.map(row=><div key={row.id}><p>{row.mine?"Ваше предложение":"Предложение второй стороны"}: {format(row.original_start)} → {format(row.proposed_start)}. {rescheduleLabels[row.state]}</p>
    {active&&row.state==="PENDING"&&(row.mine?<button aria-label={rowLabel("Отозвать",row)} disabled={busy} onClick={()=>decide(row,"CANCELLED")}>Отозвать</button>:<>
     <button aria-label={rowLabel("Согласиться",row)} disabled={busy} onClick={()=>decide(row,"ACCEPTED")}>Согласиться</button>
     <button aria-label={rowLabel("Отклонить",row)} disabled={busy} onClick={()=>decide(row,"DECLINED")}>Отклонить</button></>)}
   </div>)}
  </section>}
 </div>;
}
