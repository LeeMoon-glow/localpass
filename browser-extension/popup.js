document.addEventListener('DOMContentLoaded', () => {
  const statusDot = document.getElementById('status-dot');
  const statusText = document.getElementById('status-text');
  const descText = document.getElementById('desc-text');
  
  // Try to ping the local server
  fetch('http://127.0.0.1:4848/api/passwords')
    .then(res => {
      if (res.ok || res.status === 401) { 
        statusDot.className = 'status-indicator connected';
        statusText.textContent = '服务在线 / 已解锁';
        statusText.style.color = '#10b981';
      } else {
        throw new Error('Not ok');
      }
    })
    .catch(() => {
      statusDot.className = 'status-indicator locked';
      statusText.textContent = '未连接 / 客户端已锁定';
      statusText.style.color = '#ef4444';
      descText.textContent = '无法与桌面守护进程通信。请打开 LocalPass 桌面端并输入主密码解锁。';
    });
});
