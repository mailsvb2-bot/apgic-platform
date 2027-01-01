"use client";

import {useEffect,useRef,useState} from "react";
import {SPECIALIST_SCHEDULE_IDENTITY_HEADER as OWNER_HEADER,initialSchedulePolicy,parseSchedulePolicy,schedulePolicyValid,sameSchedulePolicy,conditionalSchedulePolicyRequest,scheduleMutationAcknowledged,scheduleMutationDefinitive,ScheduleConflict,type SchedulePolicy as Policy} from "../../../../packages/contracts/src/specialist-calendar";

const days=["Пн","Вт","Ср","Чт","Пт","Сб","Вс"];
const initial=()=>initialSchedulePolicy("UTC");
function timeLabel(n:number){return String(Math.floor(n/60)).padStart(2,"0")+":"+String(n%60).padStart(2,"0");}
function minutes(s:string){const [h,m]=s.split(":").map(Number);return h*60+m;}
async function readPolicy(identity:string,signal?:AbortSignal):Promise<Policy|null>{
 const res=await fetch("/v1/specialist/schedule-policy",{credentials:"include",cache:"no-store",redirect:"error",headers:{[OWNER_HEADER]:identity},signal:signal??AbortSignal.timeout(15000)});
 if(!res.ok)throw Object.assign(Error("Не удалось получить политику расписания."),{status:res.status});
 const body=parseSchedulePolicy(await res.json(),identity);
 if(!body)throw Error("Сервер не подтвердил владельца политики расписания.");
 return body.policy;
}
type PolicyAttempt={draft:Policy;acknowledged:boolean};
export function SchedulePolicyEditor({onSaved,onUnconfirmed,expectedIdentity}:{onSaved:(policy:Policy|null)=>void;onUnconfirmed:()=>void;expectedIdentity:string}){
 const [open,setOpen]=useState(false),[p,setP]=useState<Policy|null>(null),[busy,setBusy]=useState(false);
 const [message,setMessage]=useState(""),[error,setError]=useState(""),[pending,setPending]=useState<PolicyAttempt|null>(null);
 const lock=useRef(false),epoch=useRef(0),expected=useRef<Policy|null|undefined>(undefined);
 useEffect(()=>{
  if(!open)return;
  const controller=new AbortController();
  setBusy(true);setError("");setMessage("");setP(null);setPending(null);lock.current=false;expected.current=undefined;
  void readPolicy(expectedIdentity,controller.signal).then(value=>{if(!controller.signal.aborted){expected.current=value;setP(value??initial());setMessage(value?"":"Политика ещё не настроена. Ограничения начнут действовать после сохранения.");}}).catch(e=>{if(!controller.signal.aborted)setError(e.message);}).finally(()=>{if(!controller.signal.aborted)setBusy(false);});
  return()=>{controller.abort();epoch.current++;};
 },[open,expectedIdentity]);
 async function save(readOnly=false){
  if(!p||lock.current||expected.current===undefined||readOnly!==Boolean(pending)||document.visibilityState!=="visible")return;
  if(!readOnly&&!schedulePolicyValid(p)){setError("Проверьте часовой пояс, рабочие дни, часы, перерыв и лимит.");return;}
  const baseline=expected.current,generation=epoch.current,current=()=>epoch.current===generation;
  let attempt=pending??{draft:p,acknowledged:false};
  lock.current=true;setBusy(true);setError("");setMessage("");
  try{
   if(!readOnly){
    const request=conditionalSchedulePolicyRequest(baseline,attempt.draft);
    // While the exact policy is changing, even calendar rows under the old
    // policy cannot be presented as current or used for another command.
    onUnconfirmed();
    try{
     const res=await fetch(request.path,{method:request.method,credentials:"include",redirect:"error",headers:{"Content-Type":"application/json",[OWNER_HEADER]:expectedIdentity},body:JSON.stringify(request.body),signal:AbortSignal.timeout(15000)});
     attempt={...attempt,acknowledged:scheduleMutationAcknowledged(res)};
    }catch(cause){if(scheduleMutationDefinitive(cause))throw cause;}
   }
   if(!current())return;
   // Once a conditional mutation may have committed, preserve its immutable
   // target. A failed readback must never permit a second blind mutation.
   setPending(attempt);
   const actual=await readPolicy(expectedIdentity);
   if(!current())return;
   expected.current=actual;setPending(null);onSaved(actual);
   if(actual&&sameSchedulePolicy(actual,attempt.draft)){
    setP(actual);setMessage(attempt.acknowledged?"Политика сохранена и подтверждена сервером.":"Точная политика уже действует; исходный ответ не подтверждён.");
   }else setError("Сохранённая политика отличается. Черновик остался в форме; проверьте его и отдельно сохраните при необходимости.");
  }catch(e){
   if(current()){
    const status=(e as {status?:number})?.status;
    if(status===401||status===403||e instanceof Error&&e.message==="Сессия специалиста изменилась."){
     expected.current=undefined;setP(null);setPending(null);onUnconfirmed();setError("Сессия специалиста изменилась. Обновите календарь.");
    }else if(e instanceof ScheduleConflict){
     setError(e.message);expected.current=undefined;setP(null);setPending(null);onUnconfirmed();
     try{const actual=await readPolicy(expectedIdentity);if(current()){expected.current=actual;setP(actual??initial());onSaved(actual);}}
     catch{if(current())setError("Расписание изменилось. Повторно откройте настройки, чтобы прочитать текущую политику.");}
    }else if(scheduleMutationDefinitive(e)){
     setError(e instanceof Error?e.message:"Не удалось сохранить политику.");
     try{const actual=await readPolicy(expectedIdentity);if(current()){expected.current=actual;onSaved(actual);}}
     catch{if(current()){expected.current=undefined;setP(null);setError("Изменение отклонено. Повторно откройте настройки, чтобы прочитать текущую политику.");}}
    }
    else{setPending(attempt);onUnconfirmed();setError("Сохранение не подтверждено. Проверьте сохранённую политику без повторной записи.");}
   }
  }
  finally{if(current()){lock.current=false;setBusy(false);}}
 }
 return <section aria-label="Политика рабочего времени">
  <button type="button" disabled={busy} onClick={()=>setOpen(!open)} aria-expanded={open}>Настройки рабочего времени</button>
  {open&&<><p>Ограничения действуют для новых записей. Уже подтверждённые записи не отменяются.</p>
  {error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}
  {busy&&!p&&<p role="status">Загрузка политики…</p>}
  {p&&<form onSubmit={e=>{e.preventDefault();void save();}}>
   <fieldset disabled={busy||!!pending}><legend>Рабочие дни и часы</legend>
   <label>Часовой пояс <input required value={p.timezone} onChange={e=>setP({...p,timezone:e.target.value})}/></label>
   <div>{days.map((day,i)=><label key={day}><input type="checkbox" checked={Boolean(p.working_days&(1<<i))} onChange={e=>setP({...p,working_days:e.target.checked?p.working_days|(1<<i):p.working_days&~(1<<i)})}/>{day} </label>)}</div>
   <label>Начало рабочего дня <input required type="time" value={timeLabel(p.start_minute)} onChange={e=>setP({...p,start_minute:minutes(e.target.value)})}/></label>
   <label>Конец рабочего дня <input required type="time" value={timeLabel(Math.min(p.end_minute,1439))} onChange={e=>setP({...p,end_minute:minutes(e.target.value)})}/>{p.end_minute===1440?" · 24:00":null}<button type="button" onClick={()=>setP({...p,end_minute:1440})}>До полуночи</button></label>
   <label><input type="checkbox" checked={p.break_end>p.break_start} onChange={e=>setP({...p,break_start:e.target.checked?720:0,break_end:e.target.checked?780:0})}/> Перерыв</label>
   {p.break_end>p.break_start&&<><label>Начало перерыва <input required type="time" value={timeLabel(p.break_start)} onChange={e=>setP({...p,break_start:minutes(e.target.value)})}/></label><label>Конец перерыва <input required type="time" value={timeLabel(Math.min(p.break_end,1439))} onChange={e=>setP({...p,break_end:minutes(e.target.value)})}/>{p.break_end===1440?" · 24:00":null}<button type="button" onClick={()=>setP({...p,break_end:1440})}>До полуночи</button></label></>}
   <label><input type="checkbox" checked={p.duty_end>p.duty_start} onChange={e=>setP({...p,duty_start:e.target.checked?p.start_minute:0,duty_end:e.target.checked?p.end_minute:0})}/> Отдельные часы дежурства</label>
   {p.duty_end>p.duty_start&&<><label>Начало дежурства <input required type="time" value={timeLabel(p.duty_start)} onChange={e=>setP({...p,duty_start:minutes(e.target.value)})}/></label><label>Конец дежурства <input required type="time" value={timeLabel(Math.min(p.duty_end,1439))} onChange={e=>setP({...p,duty_end:minutes(e.target.value)})}/>{p.duty_end===1440?" · 24:00":null}<button type="button" onClick={()=>setP({...p,duty_end:1440})}>До полуночи</button></label></>}
   <label><input type="checkbox" checked={p.priority_end>p.priority_start} onChange={e=>setP({...p,priority_start:e.target.checked?p.start_minute:0,priority_end:e.target.checked?p.end_minute:0})}/> Предпочтительные часы записи</label>
   {p.priority_end>p.priority_start&&<><label>Начало предпочтительного интервала <input required type="time" value={timeLabel(p.priority_start)} onChange={e=>setP({...p,priority_start:minutes(e.target.value)})}/></label><label>Конец предпочтительного интервала <input required type="time" value={timeLabel(Math.min(p.priority_end,1439))} onChange={e=>setP({...p,priority_end:minutes(e.target.value)})}/>{p.priority_end===1440?" · 24:00":null}<button type="button" onClick={()=>setP({...p,priority_end:1440})}>До полуночи</button></label></>}
   <label>Максимум встреч в день <input type="number" min={1} max={100} required value={p.max_meetings} onChange={e=>setP({...p,max_meetings:Number(e.target.value)})}/></label>
   <button type="submit">Сохранить политику</button>
   </fieldset>
   {pending&&<button type="button" disabled={busy} onClick={()=>void save(true)}>Проверить сохранённую политику</button>}
  </form>}</>}
 </section>;
}
