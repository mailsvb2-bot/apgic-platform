"use client";
import {FormEvent,useCallback,useEffect,useRef,useState} from "react";
import type {SpecialistPublicDetails as Details} from "../../../../packages/contracts/src/generated/apgic-v1";
import {normalizeSpecialistDetails,requireOwnedPublicDetails,saveOwnedPublicDetails,specialistDetailsIdentityHeader,specialistDetailsPath,type OwnedPublicDetails} from "../../../../packages/contracts/src/specialist-public-details";
export function SpecialistPublicEditor({identity,profileID}:{identity:string;profileID:string}){
 const [basis,setBasis]=useState<OwnedPublicDetails|null>(null),[conflict,setConflict]=useState<OwnedPublicDetails|null>(null),[busy,setBusy]=useState(false);
 const [notice,setNotice]=useState("");
 const [headline,setHeadline]=useState(""),[about,setAbout]=useState(""),[years,setYears]=useState(0),[languages,setLanguages]=useState("ru"),[limitations,setLimitations]=useState("");
 const generation=useRef(0),locked=useRef(false);
 const populate=useCallback((data:Details)=>{setHeadline(data.headline);setAbout(data.about);setYears(data.experience_years);setLanguages(data.languages.join(", "));setLimitations(data.limitations.join("\n"));},[]);
 const request=useCallback(async(method:"GET"|"PUT",body?:unknown)=>{
  const response=await fetch(specialistDetailsPath,{method,credentials:"include",cache:"no-store",redirect:"error",headers:{[specialistDetailsIdentityHeader]:identity,...(method==="PUT"?{"Content-Type":"application/json"}:{})},...(body===undefined?{}:{body:JSON.stringify(body)}),signal:AbortSignal.timeout(15000)});
  if(!response.ok)throw Object.assign(Error("Анкета не подтверждена сервером."),{status:response.status});
  return requireOwnedPublicDetails(await response.json(),identity,profileID);
 },[identity,profileID]);
 const invalidate=useCallback(()=>{generation.current++;locked.current=false;setBusy(false);setBasis(null);setConflict(null);populate({headline:"",about:"",experience_years:0,languages:["ru"],limitations:[]});},[populate]);
 const reload=useCallback(async()=>{
  invalidate();const epoch=generation.current;locked.current=true;setBusy(true);setNotice("");
  try{const value=await request("GET");if(epoch!==generation.current)return;setBasis(value);populate(value.details);}
  catch{if(epoch===generation.current)setNotice("Не удалось подтвердить текущий кабинет и анкету. Обновите кабинет.");}
  finally{if(epoch===generation.current){locked.current=false;setBusy(false);}}
 },[request,invalidate,populate]);
 useEffect(()=>{
  void reload();
  const reset=()=>{invalidate();setNotice("Сессия изменена. Повторите проверку анкеты.");};
  const hide=()=>{if(document.visibilityState!=="visible")reset();};
  window.addEventListener("apgic:client-session-established",reset);window.addEventListener("pagehide",reset);document.addEventListener("visibilitychange",hide);
  return()=>{generation.current++;locked.current=false;window.removeEventListener("apgic:client-session-established",reset);window.removeEventListener("pagehide",reset);document.removeEventListener("visibilitychange",hide);};
 },[reload,invalidate]);
 async function save(e:FormEvent){
  e.preventDefault();if(!basis||conflict||locked.current||document.visibilityState!=="visible")return;
  const epoch=generation.current,current=()=>epoch===generation.current&&document.visibilityState==="visible";
  let draft:Details;
  try{draft=normalizeSpecialistDetails({headline,about,experience_years:years,languages:languages.split(",").map(x=>x.trim()).filter(Boolean),limitations:limitations.split("\n").map(x=>x.trim()).filter(Boolean)});}
  catch(error){setNotice(error instanceof Error?error.message:"Проверьте поля.");return;}
  locked.current=true;setBusy(true);setNotice("");
  try{
   const result=await saveOwnedPublicDetails(basis,draft,current,()=>request("GET"),(expected,details)=>request("PUT",{expected:{profile_id:expected.profile_id,revision:expected.revision},details}));
   if(!result||!current())return;
   if(result.confirmed){setBasis(result.snapshot);populate(result.snapshot.details);setNotice("Описание сохранено и повторно загружено с сервера. Публикация зависит от проверки квалификации.");}
   else if(result.conflict){setConflict(result.snapshot);setNotice("Анкета уже изменилась. Ваш черновик сохранён в форме; сверяйте актуальные данные перед повтором.");}
   else setNotice("Сохранение не подтверждено. Черновик сохранён; можно проверить данные повторно.");
  }catch(error){if(current()){const status=(error as {status?:number})?.status;if(status===401||status===403){invalidate();setNotice("Кабинет изменился. Обновите его перед редактированием.");}else setNotice("Сохранение не подтверждено. Проверьте соединение и актуальные данные.");}}
  finally{if(current()){locked.current=false;setBusy(false);}}
 }
 return <section className="panel specialist-form" aria-labelledby="public-details-title">
  <h3 id="public-details-title">Описание публичной анкеты</h3>
  <p>Эти сведения увидят клиенты только после проверки и публикации. Не вводите личные контакты, реквизиты или номера документов.</p>
  {basis?<form onSubmit={save}>
   <fieldset disabled={busy} style={{border:0,padding:0,margin:0,minWidth:0}}>
   <label htmlFor="public-headline">Короткое профессиональное описание</label>
   <input id="public-headline" maxLength={120} value={headline} onChange={e=>setHeadline(e.target.value)}/>
   <label htmlFor="public-bio">О себе и подходе</label>
   <textarea id="public-bio" maxLength={3000} rows={6} value={about} onChange={e=>setAbout(e.target.value)}/>
   <label htmlFor="public-experience">Опыт работы (лет, по заявлению специалиста)</label>
   <input id="public-experience" type="number" min={0} max={75} value={years} onChange={e=>setYears(Number(e.target.value))}/>
   <label htmlFor="public-languages">Языки (коды через запятую, например ru, en)</label>
   <input id="public-languages" value={languages} onChange={e=>setLanguages(e.target.value)}/>
   <label htmlFor="public-limitations">С чем не работаете (одна тема на строку)</label>
   <textarea id="public-limitations" rows={3} value={limitations} onChange={e=>setLimitations(e.target.value)}/>
   <button type="submit" disabled={busy||!!conflict}>Сохранить описание</button>
   </fieldset>
  </form>:<button type="button" disabled={busy} onClick={()=>void reload()}>Проверить мою анкету</button>}
  {conflict&&<section aria-label="Актуальная анкета на сервере">
   <h4>Актуальная анкета на сервере</h4>
   <p>{conflict.details.headline}</p><p style={{whiteSpace:"pre-wrap"}}>{conflict.details.about}</p>
   <p>Опыт: {conflict.details.experience_years} лет. Языки: {conflict.details.languages.join(", ")}.</p><p>{conflict.details.limitations.join("; ")}</p>
   <button type="button" onClick={()=>{setBasis(conflict);populate(conflict.details);setConflict(null);setNotice("Актуальная анкета загружена.");}}>Загрузить актуальную анкету</button>
   <button type="button" onClick={()=>{setBasis(conflict);setConflict(null);setNotice("Черновик сохранён в форме. Проверьте его и отдельно нажмите «Сохранить описание».");}}>Оставить мой черновик</button>
  </section>}
  {notice?<p className="form-help" role="status">{notice}</p>:null}
 </section>;
}
