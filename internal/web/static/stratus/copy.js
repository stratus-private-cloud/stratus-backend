// The share page's button: the system's share sheet where there is one, and
// copying the link where there is not.
//
// A share page hands back a URL to send somebody, and copying it by hand from a
// text field is the sort of small misery that makes a feature feel unfinished;
// on a phone, the sheet that sends it is one step shorter still. There is no
// way to do either without script: the content security policy is script-src
// 'self' with no 'unsafe-inline', so not even an onclick attribute would run --
// which is why this is a file rather than three characters in the markup.
//
// It degrades by construction. The button ships hidden and this is what shows
// it, so a browser with no script shows the field alone, which is what the page
// was before.
document.querySelectorAll("[data-copies]").forEach(function (button) {
  var field = document.getElementById(button.getAttribute("data-copies"));
  if (!field) {
    return;
  }
  var shares = !!navigator.share &&
    (!navigator.canShare || navigator.canShare({ url: field.value }));
  if (!shares && !navigator.clipboard) {
    return;
  }

  function copy() {
    if (!navigator.clipboard) {
      return;
    }
    navigator.clipboard.writeText(field.value).then(function () {
      var was = button.textContent;
      // Both words are the page's, in its language (#738).
      button.textContent = button.getAttribute("data-copied");
      setTimeout(function () {
        button.textContent = was;
      }, 1500);
    });
  }

  if (shares) {
    button.textContent = button.getAttribute("data-share");
  }
  button.classList.remove("d-none");
  button.addEventListener("click", function () {
    if (!shares) {
      copy();
      return;
    }
    navigator.share({ title: button.getAttribute("data-title") || "", url: field.value })
      .catch(function (e) {
        // Closing the sheet is an answer; anything else is a sheet that could
        // not open, and the link still has to go somewhere.
        if (e.name !== "AbortError") {
          copy();
        }
      });
  });
});
