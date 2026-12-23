"use client";
import {useEffect,useRef,useState} from "react";
import {localMinuteToISO,parseRescheduleRequest,parseRescheduleRequests,rescheduleLabels,type RescheduleRequest} from "../../../packages/contracts/src/booking-reschedule-request";

export default function BookingReschedulePanel({bookingID,onChanged,onSessionLost}:{bookingID:string;onChanged:(start:string)=>void;onSessionLost?:()=>void}){
 const [open,setOpen]=useState(false),[rows,setRows]=useState<RescheduleRequest[]>([]),[time,setTime]=useState(""),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),working=useRef(false),retry=useRef<{time:string;key:string}|null>(null);
 useEffect(()=>()=>{generation.current++;},[bookingID]);
 const path="/v1/bookings/"+encodeURIComponent(bookingID)+"/reschedule-requests";
 const format=(s:string)=>new Date(s).toLocaleString("ru-RU");
 useEffect(()=>{
  let alive=true;
  const controller=new AbortController();
  const poll=async()=>{
   if(working.current)return;
   const epoch=generation.current;
   try{
    const response=await fetch(path,{credentials:"include",cache:"no-store",signal:controller.signal});
    if(!alive||epoch!==generation.current)return;
    if(response.status===401||response.status===403){setRows([]);return;}
    if(response.ok){const value=parseRescheduleRequests(await response.json(),bookingID);if(alive&&epoch===generation.current)setRows(value);}
   }catch{/* An unavailable read must not fabricate a proposal. */}
  };
  void poll();const timer=window.setInterval(()=>{if(document.visibilityState==="visible")void poll();},60000);
  return()=>{alive=false;controller.abort();window.clearInterval(timer);};
 },[bookingID,path]);
 const incoming=rows.filter(q=>q.state==="PENDING"&&!q.mine).length;

 async function request(url:string,init:RequestInit={}){
  const res=await fetch(url,{...init,credentials:"include",cache:"no-store"});
  if(res.status===401||res.status===403){generation.current++;setRows([]);setOpen(false);setBusy(false);working.current=false;onSessionLost?.();throw new Error("Сессия истекла.");}
  if(!res.ok)throw new Error(res.status===409?"Время недоступно или запись уже изменилась.":"Не удалось выполнить действие.");
  return res.json();
 }
 async function run(operation:(current:()=>boolean)=>Promise<void>){
  if(working.current)return;working.current=true;const epoch=++generation.current;const current=()=>epoch===generation.current;
  setBusy(true);setError("");
  try{await operation(current);}catch(e){if(current())setError(e instanceof Error?e.message:"Не удалось выполнить действие.");}
  finally{if(current()){working.current=false;setBusy(false);}}
 }
 async function refresh(current:()=>boolean){
  const value=await request(path);if(current())setRows(parseRescheduleRequests(value,bookingID));
 }
 function propose(){
  void run(async current=>{
   const start=localMinuteToISO(time);
   if(retry.current?.time!==start)retry.current={time:start,key:crypto.randomUUID()};
   const value=parseRescheduleRequest(await request(path,{method:"POST",headers:{"Content-Type":"application/json","Idempotency-Key":retry.current.key},body:JSON.stringify({proposed_start:start})}),bookingID);
   if(!current())return;if(value.proposed_start!==start&&Date.parse(value.proposed_start)!==Date.parse(start)||!value.mine)throw new Error("Предложение не подтверждено.");
   retry.current=null;setTime("");await refresh(current);
  });
 }
 function decide(row:RescheduleRequest,decision:string){
  void run(async current=>{
   const value=parseRescheduleRequest(await request(path+"/"+encodeURIComponent(row.id)+"/decision",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({decision})}),bookingID);
   if(!current())return;
   if(value.id!==row.id||value.state!==decision||Date.parse(value.proposed_start)!==Date.parse(row.proposed_start))throw new Error("Решение не подтверждено.");
   await refresh(current);
   if(current()&&decision==="ACCEPTED")onChanged(value.proposed_start);
  });
 }
 return <div className="consultation-reschedule">
  <button type="button" disabled={busy} onClick={()=>{if(open){setOpen(false);setRows([]);}else{setOpen(true);void run(refresh);}}}>{open?"Скрыть предложения":"Перенести консультацию / предложения"}</button>{incoming>0&&<strong role="status"> На согласование: {incoming}</strong>}
  {open&&<section aria-label="Согласование переноса консультации">
  <p>Выберите новую дату и время по часовому поясу вашего устройства. Пока другая сторона не согласится, запись и оплата не меняются. Занятые чужими записями интервалы защищены.</p>
  <form onSubmit={e=>{e.preventDefault();propose();}}><label>Новая дата и время <input required type="datetime-local" step={60} value={time} onChange={e=>setTime(e.target.value)}/></label>
   <button disabled={busy} type="submit">Предложить перенос</button>
  </form>
  <button type="button" disabled={busy} onClick={()=>void run(refresh)}>Обновить предложения</button>
  {busy&&<p role="status">Проверяем…</p>}{error&&<p role="alert">{error}</p>}
  {rows.map(row=><div key={row.id}><p>{row.mine?"Ваше предложение":"Предложение второй стороны"}: {format(row.original_start)} → {format(row.proposed_start)}. {rescheduleLabels[row.state]}</p>
    {row.state==="PENDING"&&(row.mine?<button disabled={busy} onClick={()=>decide(row,"CANCELLED")}>Отозвать</button>:<>
     <button disabled={busy} onClick={()=>decide(row,"ACCEPTED")}>Согласиться</button>
     <button disabled={busy} onClick={()=>decide(row,"DECLINED")}>Отклонить</button></>)}
   </div>)}
  </section>}
 </div>;
}
