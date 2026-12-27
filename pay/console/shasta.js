"use strict";
const el=id=>document.getElementById(id);
const link=location.hash.slice(1);
const stamp=t=>new Date(t*1000).toLocaleString();
let timer, busy=false, bill, offset, checked;
function hideAddress(){
  el("destination").hidden=true;
  el("address").textContent="";
}
function tick(){
  if (!bill) return;
  const left=bill.Expires-Math.floor((Date.now()+offset)/1000);
  if(!el("destination").hidden && (left<=0 || Date.now()-checked>20000)){
    hideAddress();
    el("help").textContent="Wait for a fresh payment status. Do not send funds.";
  }
  el("clock").textContent=!el("destination").hidden ?
    Math.floor(left/60)+":"+String(left%60).padStart(2,"0")+" left" : "";
}
function render({Bill:b,Current,Merchant,Now}){
  bill=b;
  checked=Date.now();
  offset=Now*1000-checked;
  const messages={
    Waiting:"Send the exact amount once from a separate Shasta account. Already sent? Wait for finality. Do not send again.",
    Pending:"Only send the remaining balance if your earlier transfers have all finalized.",
    Received:"Exact transfer received. Verifying payment. Do not send again.",
    Monitoring:"Payment time is over. We are checking finalized blocks. Do not send funds.",
    Review:"Contact the merchant for review. Do not send more funds.",
    Paid:"Payment verified. Your test receipt is ready.",
    Expired:"This invoice has expired. Ask for a new invoice."
  };
  const active=["Waiting","Pending","Monitoring","Received"].includes(b.State);
  const topUp=b.State==="Pending" && b.Exception==="Underpayment" && b.Due && b.Address && Current;
  const excess=b.State==="Paid" && b.Exception==="Overpayment";
  const late=b.State==="Expired" && b.Exception==="Late payment";
  if(b.Exception==="Underpayment") messages.Expired="Payment window closed. Contact the merchant about your partial payment.";
  if(late) messages.Expired="Payment arrived late. Contact the merchant. Do not send again.";
  if(excess) messages.Paid="Payment verified. Contact the merchant about the excess. No more funds are due.";
  if(b.State==="Pending" && !topUp) messages.Pending="Balance unavailable. Do not send funds.";
  const states={Waiting:"Pending",Received:"Processing",Paid:"Paid · Test",Review:"Needs review",Monitoring:"Expired"};
  const status=states[b.State] || b.State;
  el("total-label").hidden=el("total").hidden=!topUp;
  el("extra-label").hidden=el("extra").hidden=!excess;
  el("value").textContent=topUp?"Copy balance":"Copy amount";
  el("monitor-label").hidden=b.State!=="Monitoring";
  el("until").hidden=b.State!=="Monitoring";
  const text={merchant:Merchant,reference:b.Order,amount:(topUp?b.Due:b.Expected)+" "+b.Asset,
    "amount-label":topUp?"Remaining balance":"Invoice total",
    total:b.Expected+" "+b.Asset,extra:excess?b.Excess+" "+b.Asset:"",
    state:status+(b.Exception?" · "+b.Exception:""),received:b.State==="Review"||late?"Under review":b.Received+" "+b.Asset,
    expires:stamp(b.Delivered || b.Expires),until:stamp(b.Until),delivery:b.Delivered?"Simulated once":"None",
    contract:b.Contract?"Shasta TRC20 · "+b.Contract:"Native TRX · Shasta",
    help:!Current&&active?"Scanner delayed. Do not send funds.":messages[b.State],
    "bill-note":"Checked "+new Date().toLocaleTimeString()+(active?" · Auto refresh every 8 seconds":"")};
  for(const [id,value] of Object.entries(text)) el(id).textContent=value;
  hideAddress();
  if(Current && (b.State==="Waiting" || topUp) && b.Address){
    el("address").textContent=b.Address;
    el("destination").hidden=false;
  }
  el("time-label").textContent=b.Delivered?"Paid at":"Payment deadline";
  el("invoice").hidden=false;
  el("print").hidden=!b.Delivered;
  tick();
  return active;
}
async function refresh(){
  if(busy || document.hidden) return;
  clearTimeout(timer);
  busy=true;
  el("refresh").disabled=true;
  let retry=true;
  try{
    if(!/^[0-9a-f]{48}$/.test(link)){retry=false;throw Error();}
    const r=await fetch("api/test-invoice",{method:"POST",credentials:"omit",cache:"no-store",
      signal:AbortSignal.timeout(6500),headers:{"Content-Type":"application/json","X-11Pay":"console"},
      body:JSON.stringify({Link:link})});
    if(!r.ok) throw Error();
    retry=render(await r.json());
  }catch{
    bill=null;
    hideAddress();
    el("invoice").hidden=true;
    el("print").hidden=true;
    el("bill-note").textContent="Invoice unavailable. Check the link or retry. Do not send funds.";
  }finally{
    busy=false;
    el("refresh").disabled=false;
    if(retry)timer=setTimeout(refresh,8000);
  }
}
for(const id of ["copy","value"]) el(id).onclick=async()=>{
  tick();
  if(!bill || el("destination").hidden) return;
  try{
    await navigator.clipboard.writeText(id==="copy"?bill.Address:bill.State==="Pending"?bill.Due:bill.Expected);
    el("bill-note").textContent=id==="copy"?"Address copied":"Amount copied";
  }catch{el("bill-note").textContent="Select the text to copy it manually.";}
};
el("refresh").onclick=refresh;
el("print").onclick=()=>window.print();
window.addEventListener("hashchange",()=>location.reload());
document.addEventListener("visibilitychange",()=>{hideAddress();refresh();});
setInterval(tick,1000);
refresh();
