"use client";

import {useEffect,useRef,useState} from "react";

type Policy={timezone:string;working_days:number;start_minute:number;end_minute:number;break_start:number;break_end:number;max_meetings:number;duty_start:number;duty_end:number;priority_start:number;priority_end:number};
const days=["Пн","Вт","Ср","Чт","Пт","Сб","Вс"];
const initial=():Policy=>({timezone:Intl.DateTimeFormat().resolvedOptions().timeZone||"UTC",working_days:31,start_minute:540,end_minute:1080,break_start:0,break_end:0,max_meetings:6,duty_start:0,duty_end:0,priority_start:0,priority_end:0});
function timeLabel(n:number){return String(Math.floor(n/60)).padStart(2,"0")+":"+String(n%60).padStart(2,"0");}
function minutes(s:string){const [h,m]=s.split(":").map(Number);return h*60+m;}
async function readPolicy(signal?:AbortSignal):Promise<Policy|null>{
 const res=await fetch("/v1/specialist/schedule-policy",{credentials:"include",cache:"no-store",signal});
 if(!res.ok)throw Error("Не удалось получить политику расписания.");
 const body=await res.json();
 if(!("policy" in body))throw Error("Сервер не подтвердил политику расписания.");
 return body.policy;
}
export function SchedulePolicyEditor({onSaved}:{onSaved:()=>void}){
 const [open,setOpen]=useState(false),[p,setP]=useState<Policy|null>(null),[busy,setBusy]=useState(false);
 const [message,setMessage]=useState(""),[error,setError]=useState("");
 const lock=useRef(false);
 useEffect(()=>{
  if(!open)return;
  const controller=new AbortController();
  setBusy(true);setError("");setMessage("");setP(null);
  void readPolicy(controller.signal).then(value=>{if(!controller.signal.aborted){setP(value??initial());setMessage(value?"":"Политика ещё не настроена. Ограничения начнут действовать после сохранения.");}}).catch(e=>{if(!controller.signal.aborted)setError(e.message);}).finally(()=>{if(!controller.signal.aborted)setBusy(false);});
  return()=>controller.abort();
 },[open]);
 async function save(){
  if(!p||lock.current)return;
  lock.current=true;setBusy(true);setError("");setMessage("");
  try{
   const res=await fetch("/v1/specialist/schedule-policy",{method:"PUT",credentials:"include",headers:{"Content-Type":"application/json"},body:JSON.stringify(p)});
   if(!res.ok)throw Error("Политика не сохранена. Проверьте рабочие дни, часы, перерыв и лимит.");
   const actual=await readPolicy();
   if(!actual||Object.keys(p).some(key=>actual[key as keyof Policy]!==p[key as keyof Policy]))throw Error("Сохранение не подтверждено повторным чтением.");
   setP(actual);setMessage("Политика сохранена и подтверждена сервером.");onSaved();
  }catch(e){setError(e instanceof Error?e.message:"Не удалось сохранить политику.");}
  finally{lock.current=false;setBusy(false);}
 }
 return <section aria-label="Политика рабочего времени">
  <button type="button" disabled={busy} onClick={()=>setOpen(!open)} aria-expanded={open}>Настройки рабочего времени</button>
  {open&&<><p>Ограничения действуют для новых записей. Уже подтверждённые записи не отменяются.</p>
  {error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}
  {busy&&!p&&<p role="status">Загрузка политики…</p>}
  {p&&<form onSubmit={e=>{e.preventDefault();void save();}}>
   <fieldset disabled={busy}><legend>Рабочие дни и часы</legend>
   <label>Часовой пояс <input required value={p.timezone} onChange={e=>setP({...p,timezone:e.target.value})}/></label>
   <div>{days.map((day,i)=><label key={day}><input type="checkbox" checked={Boolean(p.working_days&(1<<i))} onChange={e=>setP({...p,working_days:e.target.checked?p.working_days|(1<<i):p.working_days&~(1<<i)})}/>{day} </label>)}</div>
   <label>Начало рабочего дня <input required type="time" value={timeLabel(p.start_minute)} onChange={e=>setP({...p,start_minute:minutes(e.target.value)})}/></label>
   <label>Конец рабочего дня <input required type="time" value={timeLabel(Math.min(p.end_minute,1439))} onChange={e=>setP({...p,end_minute:minutes(e.target.value)})}/></label>
   <label><input type="checkbox" checked={p.break_end>p.break_start} onChange={e=>setP({...p,break_start:e.target.checked?720:0,break_end:e.target.checked?780:0})}/> Перерыв</label>
   {p.break_end>p.break_start&&<><label>Начало перерыва <input required type="time" value={timeLabel(p.break_start)} onChange={e=>setP({...p,break_start:minutes(e.target.value)})}/></label><label>Конец перерыва <input required type="time" value={timeLabel(Math.min(p.break_end,1439))} onChange={e=>setP({...p,break_end:minutes(e.target.value)})}/></label></>}
   <label><input type="checkbox" checked={p.duty_end>p.duty_start} onChange={e=>setP({...p,duty_start:e.target.checked?p.start_minute:0,duty_end:e.target.checked?p.end_minute:0})}/> Отдельные часы дежурства</label>
   {p.duty_end>p.duty_start&&<><label>Начало дежурства <input required type="time" value={timeLabel(p.duty_start)} onChange={e=>setP({...p,duty_start:minutes(e.target.value)})}/></label><label>Конец дежурства <input required type="time" value={timeLabel(Math.min(p.duty_end,1439))} onChange={e=>setP({...p,duty_end:minutes(e.target.value)})}/></label></>}
   <label><input type="checkbox" checked={p.priority_end>p.priority_start} onChange={e=>setP({...p,priority_start:e.target.checked?p.start_minute:0,priority_end:e.target.checked?p.end_minute:0})}/> Предпочтительные часы записи</label>
   {p.priority_end>p.priority_start&&<><label>Начало предпочтительного интервала <input required type="time" value={timeLabel(p.priority_start)} onChange={e=>setP({...p,priority_start:minutes(e.target.value)})}/></label><label>Конец предпочтительного интервала <input required type="time" value={timeLabel(Math.min(p.priority_end,1439))} onChange={e=>setP({...p,priority_end:minutes(e.target.value)})}/></label></>}
   <label>Максимум встреч в день <input type="number" min={1} max={100} required value={p.max_meetings} onChange={e=>setP({...p,max_meetings:Number(e.target.value)})}/></label>
   <button type="submit">Сохранить политику</button>
   </fieldset>
  </form>}</>}
 </section>;
}
