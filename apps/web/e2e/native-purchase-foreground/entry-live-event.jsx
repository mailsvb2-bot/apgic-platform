// Actual native purchase component; only the host primitives and signed HTTP fixture are adapted.
import React,{useCallback} from 'react';
import {createRoot} from 'react-dom/client';
import NativePurchasedEntitlementsPanel from '../../../mobile/src/native-purchased-entitlements-panel.tsx';
const W=window;
const owner='00000000-0000-4000-8000-000000000001',hold='00000000-0000-4000-8000-000000000002',event='00000000-0000-4000-8000-000000000003',product='00000000-0000-4000-8000-000000000004',order='00000000-0000-4000-8000-000000000005',registration='00000000-0000-4000-8000-000000000006',date='2026-12-27T00:00:00Z';
const item={id:hold,event_id:event,product_id:product,title:'Fixture Paid Event',price_minor:52000,currency:'RUB',state:'CONSUMED',expires_at:date,payment_available:false,payment_status:'CAPTURED',refund_status:'NONE',registration_state:'REGISTERED',payment_verified:true,event_state:'PUBLISHED',starts_at:date};
const detail={identity_id:owner,observed_at:date,item,hold_created_at:date,current_reservation:true,order_id:order,order_recorded_at:date,captured_amount_minor:52000,registration_id:registration,fiscal_receipt_state:'NOT_VERIFIED',media_entry_state:'PAID_SERVICE_NOT_CONFIGURED'};
const refund={...detail,current_reservation:false,refund_verified_minor:52000,item:{...item,state:'CANCELLED',refund_status:'SUCCEEDED',registration_state:'CANCELLED',payment_verified:false}};
W.listReads=0;W.exactReads=0;W.lost=0;W.paths=[];
W.fetch=async (input,init)=>{
 const path=new URL(String(input)).pathname;
 if(init?.method&&init.method!=='GET')throw Error('unexpected mutation');
 if(init?.cache!=='no-store')throw Error('cache not disabled');
 W.paths.push(path);
 if(path==='/v1/client/personal')return Response.json({identity_id:owner,as_of:date,preferences:{display_name:'',locale:'ru',time_zone:'UTC'},upcoming:[],history:[],requests:[]});
 if(path==='/v1/live-events/me/purchases'){
  W.listReads++;if(W.listDown)return new Response(null,{status:503});
  return Response.json({identity_id:owner,observed_at:date,items:[item]});
 }
 if(path==='/v1/live-events/me/purchases/'+hold){
  W.exactReads++;if(new Headers(init?.headers).get('X-Live-Identity')!==owner)throw Error('incorrect owner');
  if(W.denied)return new Response(null,{status:403});
  if(W.holdOnce){W.holdOnce=false;await new Promise(resolve=>{W.releaseExact=resolve});}
  if(W.exactDown)return new Response(null,{status:503});
  return Response.json(W.refunded?refund:detail);
 }
 return new Response(null,{status:404});
};
function App(){const onLost=useCallback(()=>W.lost++,[]);return <NativePurchasedEntitlementsPanel kind="live-event-purchases" baseURL="https://apgic.invalid" sessionCookie="signed=fixture" identity={owner} onSessionLost={onLost}/>;}
createRoot(document.getElementById('root')!).render(<App/>);
