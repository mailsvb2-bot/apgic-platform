"use client";
import {personalDateTime} from "../../../packages/contracts/src/client-personal";
import {useEffect,useId,useRef,useState} from "react";
import {useAsyncControlFocus} from "./use-async-control-focus";
import {BookingCalendarExportLink} from "./booking-calendar-export";
import {absoluteRescheduleDraft,rescheduleDeviceZone,rescheduleAnchorMatches,relativeRescheduleDraft,relativeDraftMatches,requireAnchoredProposalReceipt,recoverAnchoredProposal,requireRescheduleDecisionReceipt,type RelativeRescheduleDraft,parseRescheduleRequest,parseRescheduleSnapshot,rescheduleAppointmentChanged,rescheduleLabels,type RescheduleRequest,type RescheduleSnapshot,type RescheduleAppointment} from "../../../packages/contracts/src/booking-reschedule-request";

export default function BookingReschedulePanel({bookingID,startsAt,endsAt,labelContext,onChanged,onSessionLost,onUnavailable}:{bookingID:string;startsAt:string;endsAt:string;labelContext?:string;onChanged:(appointment:RescheduleAppointment,focusInPanel?:boolean)=>void;onSessionLost?:()=>void;onUnavailable?:(bookingID:string)=>void}){
 const [open,setOpen]=useState(false),[snapshot,setSnapshot]=useState<RescheduleSnapshot|null>(null),[time,setTime]=useState(""),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const [direction,setDirection]=useState<"earlier"|"later">("later"),[days,setDays]=useState("0"),[hours,setHours]=useState("0"),[minutes,setMinutes]=useState("0"),[relative,setRelative]=useState<RelativeRescheduleDraft|null>(null);
 const focus=useAsyncControlFocus(busy),sectionID=useId();
 const generation=useRef(0),working=useRef(false),retry=useRef<{time:string;key:string}|null>(null);
 const absoluteAnchor=useRef<RescheduleAppointment|null>(null);
 const absoluteZone=useRef<string|null>(null);
 const clearAbsolute=()=>{absoluteAnchor.current=null;absoluteZone.current=null;setTime("");};
 const parent=useRef({startsAt,endsAt,onChanged,onSessionLost,onUnavailable});parent.current={startsAt,endsAt,onChanged,onSessionLost,onUnavailable};
 useEffect(()=>{focus.clear();generation.current++;working.current=false;retry.current=null;setSnapshot(null);setBusy(false);setOpen(false);setError("");clearAbsolute();setRelative(null);setDays("0");setHours("0");setMinutes("0");setDirection("later");return()=>{generation.current++;};},[bookingID]);
 const path="/v1/bookings/"+encodeURIComponent(bookingID)+"/reschedule-requests";
 const format=(s:string)=>personalDateTime(s,rescheduleDeviceZone());
 const rows=snapshot?.requests??[];
 const incoming=rows.filter(q=>q.state==="PENDING"&&!q.mine).length;
 const active=snapshot?.booking.state==="CONFIRMED"&&Date.parse(snapshot.booking.starts_at)>Date.now()+15*60000;

 const context=[labelContext,format(startsAt)].filter(Boolean).join(" · ");
 const label=(action:string)=>action+": "+context;
 const rowLabel=(action:string,row:RescheduleRequest)=>label(action)+"; "+format(row.original_start)+" → "+format(row.proposed_start);
 function apply(value:RescheduleSnapshot){
  focus.capture();const stale=absoluteAnchor.current&&!rescheduleAnchorMatches(absoluteAnchor.current,value.booking);
  if(stale){clearAbsolute();retry.current=null;}
  setSnapshot(value);setRelative(draft=>draft&&relativeDraftMatches(draft,value.booking)?draft:null);setError(stale?"Исходное время записи изменилось. Введите новую дату заново.":"");
  const p=parent.current;
  if(rescheduleAppointmentChanged(value,p.startsAt,p.endsAt))p.onChanged(value.booking,focus.needsFallback());
 }
 function unavailable(reason:unknown){
  focus.capture();setSnapshot(null);clearAbsolute();setRelative(null);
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
  if(!res.ok)throw Object.assign(new Error(res.status===409?"Время недоступно или запись уже изменилась.":"Не удалось выполнить действие."),{status:res.status});
  return res.json();
 }
 const receiptPath=(id:string)=>path+"?receipt_id="+encodeURIComponent(id);
 async function refresh(current:()=>boolean,signal?:AbortSignal,receiptID?:string){
  try{
   const value=await request(receiptID?receiptPath(receiptID):path,current,{signal});if(!current())return null;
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
 const captureAbsoluteAnchor=()=>{if(snapshot&&active&&!absoluteAnchor.current){absoluteAnchor.current={...snapshot.booking};absoluteZone.current=rescheduleDeviceZone();}};
 const changeAbsolute=(value:string)=>{
  // datetime-local may emit an empty intermediate value while typing. The
  // editing episode stays anchored until explicitly invalidated or submitted.
  if(!snapshot||!active){clearAbsolute();return;}
  if(absoluteAnchor.current&&!rescheduleAnchorMatches(absoluteAnchor.current,snapshot.booking)){
   clearAbsolute();retry.current=null;setError("Исходное время записи изменилось. Введите новую дату заново.");return;
  }
  captureAbsoluteAnchor();
  setTime(value);
 };
 function calculateShift(){
  setRelative(null);setError("");try{if(!snapshot)throw Error("Актуальное время записи не подтверждено.");setRelative(relativeRescheduleDraft(snapshot.booking,direction,days,hours,minutes));}catch(e){setError(e instanceof Error?e.message:"Не удалось рассчитать перенос.");}
 }
 function propose(draft?:RelativeRescheduleDraft){
  if(!active)return;
  void run(async current=>{
   if(!draft&&absoluteZone.current!==rescheduleDeviceZone()){clearAbsolute();retry.current=null;throw Error("Часовой пояс изменился. Введите новую дату заново.");}
   const selected=draft??(absoluteAnchor.current?absoluteRescheduleDraft(absoluteAnchor.current,time,absoluteZone.current??undefined):null);
   if(!selected||!relativeDraftMatches(selected,snapshot?.booking))throw Error("Запись изменилась. Введите новую дату или рассчитайте перенос заново.");
   const operation=JSON.stringify(selected);
   if(retry.current?.time!==operation)retry.current={time:operation,key:crypto.randomUUID()};
   const key=retry.current.key;
   try{
    const value=parseRescheduleRequest(await request(path,current,{method:"POST",headers:{"Content-Type":"application/json","Idempotency-Key":key},body:operation}),bookingID);
    if(!current())return;requireAnchoredProposalReceipt(value,selected,key);
   }catch(error){
    if(!current())return;
    const status=(error as {status?:number})?.status;
    if(status!==undefined&&status>=400&&status<500)throw error;
    const evidence=parseRescheduleSnapshot(await request(receiptPath(key),current),bookingID);
    if(!current())return;recoverAnchoredProposal(evidence,selected,key);
    retry.current=null;clearAbsolute();setRelative(null);apply(evidence);return;
   }
   if(!current())return;retry.current=null;clearAbsolute();setRelative(null);await refresh(current);
  });
 }
 function decide(row:RescheduleRequest,decision:"ACCEPTED"|"DECLINED"|"CANCELLED"){
  if(!active)return;
  void run(async current=>{
   let problem:unknown=null;
   try{
    const value=parseRescheduleRequest(await request(path+"/"+encodeURIComponent(row.id)+"/decision",current,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({decision})}),bookingID);
    if(!current())return;
    requireRescheduleDecisionReceipt(value,row,decision);
   }catch(e){problem=e;}
   if(!current())return;
   const readback=await refresh(current,undefined,row.id);
   if(!current())return;
   const result=readback?.requests.find(q=>q.id===row.id);
   try{if(!result)throw new Error("Решение пока не подтверждено сервером.");requireRescheduleDecisionReceipt(result,row,decision);}catch{throw problem??new Error("Решение пока не подтверждено сервером.");}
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
  <form onSubmit={e=>{e.preventDefault();propose();}}><label>Новая дата и время <input aria-label={label("Новая дата и время")} required type="datetime-local" step={60} value={time} disabled={busy||!active} onFocus={captureAbsoluteAnchor} onChange={e=>changeAbsolute(e.target.value)}/></label>
   <button aria-label={label("Предложить перенос")} disabled={busy||!active||!time} type="submit">Предложить перенос</button>
  </form>
  <fieldset disabled={busy||!active}><legend>Перенести относительно текущей записи</legend>
   <label>Направление <select aria-label={label("Направление переноса")} value={direction} onChange={e=>{setDirection(e.target.value as "earlier"|"later");setRelative(null);}}><option value="later">На более позднее время</option><option value="earlier">На более раннее время</option></select></label>
   <label>Дней <input aria-label={label("Дней переноса")} inputMode="numeric" value={days} onChange={e=>{setDays(e.target.value);setRelative(null);}}/></label>
   <label>Часов <input aria-label={label("Часов переноса")} inputMode="numeric" value={hours} onChange={e=>{setHours(e.target.value);setRelative(null);}}/></label>
   <label>Минут <input aria-label={label("Минут переноса")} inputMode="numeric" value={minutes} onChange={e=>{setMinutes(e.target.value);setRelative(null);}}/></label>
   <p>Один день = 24 часа. При смене часового пояса проверьте точную дату.</p>
   <button type="button" aria-label={label("Рассчитать новую дату")} onClick={calculateShift}>Рассчитать новую дату</button>
   {relative&&<><p role="status">Предлагаемое время: {format(relative.proposed_start)}</p><button type="button" aria-label={label("Предложить рассчитанный перенос")} onClick={()=>propose(relative)}>Предложить рассчитанный перенос</button></>}
  </fieldset>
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
