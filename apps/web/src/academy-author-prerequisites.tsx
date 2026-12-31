"use client";
import {useEffect,useRef,useState} from "react";
import {confirmAuthorPrerequisite,readAuthorPrerequisites,prerequisiteIntent,prerequisiteLabel,type AuthorPrerequisitePage,type PrerequisiteScope,type PrerequisiteIntent,type PrerequisiteRequest} from "../../../packages/contracts/src/academy-author-prerequisites";

export default function AcademyAuthorPrerequisitesEditor({scope,onSessionLost}:{scope:PrerequisiteScope;onSessionLost:()=>void}){
 const [open,setOpen]=useState(false),[page,setPage]=useState<AuthorPrerequisitePage|null>(null),[selected,setSelected]=useState(""),[busy,setBusy]=useState(false),[pending,setPending]=useState<PrerequisiteIntent|null>(null),[message,setMessage]=useState("");
 const [after,setAfter]=useState(""),[previous,setPrevious]=useState<string[]>([]),epoch=useRef(0),working=useRef(false);
 const callback=useRef(onSessionLost);callback.current=onSessionLost;
 const request:PrerequisiteRequest=async(path,body,owner)=>{
  const response=await fetch(path,{method:body?"POST":"GET",headers:{"X-Academy-Identity":owner,"Content-Type":"application/json"},credentials:"same-origin",cache:"no-store",redirect:"error",signal:AbortSignal.timeout(15000),body:body?JSON.stringify(body):undefined});
  if(!response.ok)throw Object.assign(Error("Сервер не подтвердил предварительные курсы."),{status:response.status});return response.json();
 };
 const clear=()=>{epoch.current++;working.current=false;setOpen(false);setPage(null);setSelected("");setPending(null);setBusy(false);setMessage("");setAfter("");setPrevious([]);};
 useEffect(()=>{const hide=()=>{if(document.visibilityState!=="visible")clear()};window.addEventListener("apgic:client-session-established",clear);document.addEventListener("visibilitychange",hide);return()=>{epoch.current++;window.removeEventListener("apgic:client-session-established",clear);document.removeEventListener("visibilitychange",hide)};},[scope.owner,scope.course,scope.version]);
 const reject=(error:unknown)=>{const code=(error as {status?:number})?.status;if(code===401||code===403){clear();callback.current();return;}setPage(null);setPending(null);setSelected("");setMessage("Правила временно недоступны. Прочитайте актуальные данные перед изменением.");};
 async function load(cursor="",history:string[]=[]){
  if(working.current)return;working.current=true;const generation=epoch.current,current=()=>generation===epoch.current&&document.visibilityState==="visible";
  setBusy(true);setMessage("");setSelected("");
  try{const p=await readAuthorPrerequisites(scope,request,cursor);if(current()){setPage(p);setAfter(cursor);setPrevious(history);setPending(null);}}
  catch(e){if(current())reject(e);}
  finally{if(current()){working.current=false;setBusy(false);}}
 }
 async function save(version:string,action:"ADD"|"REMOVE",readOnly=false){
  if(working.current||!page||page.state!=="DRAFT"||pending&&!readOnly)return;
  let attempt=pending;try{if(!attempt){if(readOnly)return;attempt=prerequisiteIntent(page,version,action);}}catch(e){setMessage(e instanceof Error?e.message:"Выберите курс.");return;}
  working.current=true;const generation=epoch.current,current=()=>generation===epoch.current&&document.visibilityState==="visible";
  setBusy(true);setPending(attempt);setMessage("");
  try{const result=await confirmAuthorPrerequisite(scope,attempt,request,current,readOnly);if(!result||!current())return;setPage(result.page);setSelected("");setPending(null);setAfter("");setPrevious([]);setMessage(result.confirmed?"Предварительные курсы подтверждены сервером.":"Сохранённые правила отличаются: проверьте актуальные значения.");}
  catch(error){if(!current())return;const code=(error as {status?:number})?.status;if(code===401||code===403){reject(error);return;}if(code===400||code===404||code===409||code===422){
   try{const p=await readAuthorPrerequisites(scope,request);if(current()){setPage(p);setPending(null);setSelected("");setAfter("");setPrevious([]);setMessage("Правила изменились или запрос отклонён. Проверьте текущий список.");}}
   catch(e){if(current())reject(e);}return;}
   setMessage("Изменение не подтверждено. Проверьте текущие правила без повторной записи.");
  }finally{if(current()){working.current=false;setBusy(false);}}
 }
 return <section aria-label="Предварительные курсы для потока" className="panel">
  <h3>Предварительные курсы для потока</h3>
  <p>Ученик должен завершить точную версию указанного курса перед записью в учебный поток. Меняются только правила черновика. Для выбора доступны собственные опубликованные бесплатные курсы той же области владельца; у уже выпущенной версии требования остаются неизменными.</p>
  {!open?<button type="button" onClick={()=>{setOpen(true);void load()}}>Открыть предварительные курсы</button>:<>
   <button type="button" disabled={busy||!!pending} onClick={clear}>Закрыть предварительные курсы</button>
   {message&&<p role="status">{message}</p>}
   {page&&<>
    <h4>Обязательные курсы этой версии</h4>
    {page.required.length===0?<p>Нет обязательных курсов.</p>:<ul>{page.required.map(row=><li key={row.version_id}>{prerequisiteLabel(row)} {page.state==="DRAFT"&&<button type="button" disabled={busy||!!pending} onClick={()=>void save(row.version_id,"REMOVE")}>Убрать предварительный курс</button>}</li>)}</ul>}
    {page.state==="DRAFT"&&<>
     <label htmlFor={"prerequisite-choice-"+scope.version}>Предварительный курс</label><select id={"prerequisite-choice-"+scope.version} value={selected} disabled={busy||!!pending} onChange={e=>setSelected(e.target.value)}><option value="">Выберите курс</option>{page.options.filter(row=>!page.required.some(p=>p.version_id===row.version_id)).map(row=><option key={row.version_id} value={row.version_id}>{prerequisiteLabel(row)}</option>)}</select>
     <button type="button" disabled={busy||!!pending||!selected} onClick={()=>void save(selected,"ADD")}>Добавить предварительный курс</button>
     {previous.length>0&&<button type="button" disabled={busy||!!pending} onClick={()=>void load(previous.at(-1)??"",previous.slice(0,-1))}>Предыдущие варианты</button>}
     {page.next_cursor&&<button type="button" disabled={busy||!!pending} onClick={()=>void load(page.next_cursor!,[...previous,after])}>Следующие варианты</button>}
    </>}
    {pending&&<button type="button" disabled={busy} onClick={()=>void save(pending.command.prerequisite_version_id,pending.command.action,true)}>Проверить предварительные курсы</button>}
   </>}
   {!pending&&<button type="button" disabled={busy} onClick={()=>void load()}>Обновить предварительные курсы</button>}
  </>}
 </section>;
}
