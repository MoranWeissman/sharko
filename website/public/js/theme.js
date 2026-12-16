/* Runs before first paint: restore the saved theme, and mark that JavaScript works. */
(function () {
  var r = document.documentElement;
  r.className += ' js';
  try {
    var t = localStorage.getItem('sharko-theme');
    if (t === 'light' || t === 'dark') r.setAttribute('data-theme', t);
  } catch (e) {}
})();
