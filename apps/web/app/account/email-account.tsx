"use client";

import {useEffect,useRef,useState,type FormEvent} from "react";
import "./email-account.css";

function signedInDestination(fallback:string){
 const query=new URLSearchParams(window.location.search);
 const candidate=query.get("return_to")||fallback;
 const safe=candidate.startsWith("/")&&!candidate.startsWith("//")&&!candidate.includes("\\")&&!/[\x00-\x1f]/.test(candidate)?candidate:fallback;
 let target:URL;
 try{target=new URL(safe,window.location.origin)}catch{target=new URL(fallback,window.location.origin)}
 if(target.origin!==window.location.origin||target.pathname==="/account")return "/?signed_in=1";
 target.searchParams.set("signed_in","1");return target.pathname+target.search+target.hash;
}

type Mode="login"|"register"|"reset"|"confirm"|"new-password"|"verify"|"sent"|"mfa";
export function EmailAccount({loginDestination="/"}:{loginDestination?:"/"|"/admin"}={}){
 const [mode,setMode]=useState<Mode>("login");
 const [account,setAccount]=useState<{authenticated:boolean;legacy_session:boolean;email:string;registration_available:boolean;registration_pending?:boolean;privileged:boolean}|null>(null);
 const [email,setEmail]=useState("");
 const [showPassword,setShowPassword]=useState(false);
 const [password,setPassword]=useState("");
 const [repeat,setRepeat]=useState("");
 const [code,setCode]=useState("");
 const [loginProof,setLoginProof]=useState("");
 const [token,setToken]=useState("");
 const [notice,setNotice]=useState("");
 const [busy,setBusy]=useState(false);
 const locked=useRef(false);
 useEffect(()=>{
  let active=true;
  fetch("/v1/account/email/status",{credentials:"same-origin",cache:"no-store"}).then(async r=>{if(r.ok&&active){const value=await r.json();if(!active)return;setAccount(value);if(value.registration_pending&&!value.authenticated&&loginDestination!=="/admin")setMode(previous=>previous==="login"?"sent":previous)}}).catch(()=>{});
  return()=>{active=false};
 },[loginDestination]);
 useEffect(()=>{
  const match=window.location.hash.match(/^#(register|reset|verify)=([A-Za-z0-9_-]{43})$/);
  if(match){setToken(match[2]);setMode(match[1]==="verify"?"verify":match[1]==="register"?"confirm":"new-password");window.history.replaceState(null,"",window.location.pathname+window.location.search);}
 },[]);
 async function request(path:string,body:object){
  const res=await fetch("/v1/account/email/"+path,{method:"POST",credentials:"same-origin",cache:"no-store",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
  if(!res.ok)throw new Error(res.status===429?"Слишком много попыток.":res.status===409?"На устройстве уже есть другой аккаунт. Сохраните доступ к нему перед переключением.":"Не удалось выполнить запрос. Проверьте данные или повторите позже.");
  return await res.json() as {authenticated?:boolean;mfa_required?:boolean;login_proof?:string};
 }
 useEffect(()=>{
  if(mode!=="verify"||!token||locked.current)return;
  locked.current=true;setBusy(true);
  void request("complete",{token,verify:true}).then(result=>{
   setToken("");window.history.replaceState(null,"",window.location.pathname+window.location.search);
   if(result.authenticated)window.location.assign(signedInDestination(loginDestination));
   else{setMode("login");setNotice("Почта подтверждена. Войдите в аккаунт.");}
  }).catch(()=>{setNotice("Не удалось подтвердить почту. Откройте свежую ссылку в браузере, где начали регистрацию.");}).finally(()=>{locked.current=false;setBusy(false);});
 },[mode,token,loginDestination]);
 function change(next:Mode){setLoginProof("");setMode(next);setPassword("");setRepeat("");setCode("");setNotice("");}
 async function submit(event:FormEvent){
  event.preventDefault();if(locked.current)return;
  if((mode==="register"||mode==="confirm"||mode==="new-password")&&(password.length<12||password!==repeat)){setNotice("Пароли должны совпадать и содержать не менее 12 символов.");return;}
  locked.current=true;setBusy(true);setNotice("");
  try{
   if(mode==="login"||mode==="mfa"){
    const result=await request("login",mode==="mfa"?{email,code,login_proof:loginProof}:{email,password});
    if(result.mfa_required&&result.login_proof){setLoginProof(result.login_proof);setMode("mfa");}
    else if(result.authenticated){setLoginProof("");window.location.assign(signedInDestination(loginDestination));}
    else throw new Error("Не удалось войти.");
   }
   else if(mode==="register"){await request(mode,{email,password});setMode("sent");setNotice("Если запрос допустим, письмо отправлено. Откройте ссылку в этом же браузере.");}
   else if(mode==="reset"){await request(mode,{email});setNotice("Если запрос допустим, письмо отправлено.");}
   else if(mode==="confirm"||mode==="new-password"){await request("complete",{token,password});setToken("");change("login");setNotice("Подтверждение завершено. Войдите по email и паролю.");}
  }catch(e){setNotice(e instanceof Error?e.message:"Ошибка запроса.");}
  finally{setPassword("");setRepeat("");setCode("");setBusy(false);locked.current=false;}
 }
 async function resend(){
  if(locked.current)return;
  locked.current=true;setBusy(true);
  try{await request("resend",{});setNotice("Новое письмо запрошено. Можно открыть любую действующую ссылку.");}
  catch{setNotice("Повторная отправка пока недоступна. Подождите минуту или начните регистрацию заново, если срок истёк.");}
  finally{locked.current=false;setBusy(false);}
 }
 async function logout(){
  if(locked.current)return;locked.current=true;setBusy(true);
  try{await request("logout",{});window.location.reload();}
  catch(e){setNotice(e instanceof Error?e.message:"Выход недоступен.");}
  finally{setBusy(false);locked.current=false;}
 }
 return <section className="panel apgic-email-account" aria-label="Вход и регистрация">
 {account?.authenticated&&<p>Вы вошли как <strong>{account.email}</strong> · <a href="/personal">Личный кабинет</a></p>}
 {account?.legacy_session&&<p>Привяжите email к текущему аккаунту, чтобы сохранить доступ на других устройствах.</p>}
 {account?.registration_available===false&&<p role="status">Отправка писем временно недоступна. Вход в существующий аккаунт доступен.</p>}
 <h2>{account?.authenticated&&loginDestination!=="/admin"&&mode==="login"?"Ваш аккаунт":({login:"Вход",register:"Регистрация или привязка email",reset:"Восстановление пароля",confirm:"Подтверждение email","new-password":"Новый пароль",verify:"Подтверждаем почту",sent:"Проверьте почту",mfa:"Двухфакторная авторизация"})[mode]}</h2>
 {(!account?.authenticated||loginDestination==="/admin"||mode==="verify"||mode==="confirm"||mode==="new-password"||mode==="mfa")&&<>
 {mode==="sent"&&<><p>Откройте письмо в этом же браузере. Если письмо не пришло, запросите повторную отправку.</p><button type="button" disabled={busy} onClick={()=>void resend()}>Отправить письмо повторно</button></>}
 {mode!=="sent"&&mode!=="verify"&&<form onSubmit={submit}>
 {["login","register","reset"].includes(mode)&&<label>Email <input type="email" autoComplete="email" required maxLength={254} value={email} onChange={e=>setEmail(e.target.value)} disabled={busy}/></label>}
 {["login","register","confirm","new-password"].includes(mode)&&<label>Пароль <input type={showPassword?"text":"password"} autoComplete={mode==="login"?"current-password":"new-password"} required maxLength={256} minLength={mode==="login"?1:12} value={password} onChange={e=>setPassword(e.target.value)} disabled={busy}/></label>}
 {["register","confirm","new-password"].includes(mode)&&<label>Повторите пароль <input type={showPassword?"text":"password"} autoComplete="new-password" required value={repeat} onChange={e=>setRepeat(e.target.value)} disabled={busy}/></label>}
 {["login","register","confirm","new-password"].includes(mode)&&<button type="button" onClick={()=>setShowPassword(v=>!v)}>{showPassword?"Скрыть пароль":"Показать пароль"}</button>}
 {mode==="mfa"&&<><p>Введите шестизначный код из приложения-аутентификатора. Код необходим только для административного аккаунта. Подтверждение пароля действует 3 минуты.</p><label>Одноразовый код <input required pattern="[0-9]{6}" inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={e=>setCode(e.target.value.replace(/[^0-9]/g,""))} disabled={busy}/></label></>}
 <button type="submit" disabled={busy||(mode==="mfa"&&!/^\d{6}$/.test(code))||((mode==="register"||mode==="reset")&&account?.registration_available===false)}>{mode==="login"?"Войти":mode==="register"?"Зарегистрироваться":mode==="reset"?"Отправить письмо":"Подтвердить"}</button>
 </form>}
 </>}
 <div className="email-account-actions">{(!account?.authenticated||loginDestination==="/admin")&&<><button type="button" aria-pressed={mode==="login"} disabled={busy} onClick={()=>change("login")}>Вход</button><button type="button" aria-pressed={mode==="register"} disabled={busy} onClick={()=>change("register")}>Регистрация</button><button type="button" aria-pressed={mode==="reset"} disabled={busy} onClick={()=>change("reset")}>Забыли пароль?</button></>}{account?.authenticated&&<button type="button" disabled={busy} onClick={()=>void logout()}>Выйти</button>}</div>
 <p role="status">{notice}</p>
 </section>;
}
