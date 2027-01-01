// The button beside a password field that shows what has been typed, which is
// the one way to tell a typo from a wrong password on a phone's keyboard.
//
// It ships hidden and this is what shows it, so a browser with no script gets
// the plain field it had before. Leaving the page puts the field back to
// type="password" first, so a browser never offers to remember it as text.
document.querySelectorAll("[data-reveals]").forEach(function (button) {
  var field = document.getElementById(button.getAttribute("data-reveals"));
  if (!field) {
    return;
  }
  function show(shown) {
    field.type = shown ? "text" : "password";
    // The words are the page's, in its language (#738).
    button.textContent = button.getAttribute(shown ? "data-hide" : "data-show");
    button.setAttribute("aria-pressed", shown ? "true" : "false");
  }
  button.classList.remove("d-none");
  button.addEventListener("click", function () {
    show(field.type === "password");
    field.focus();
  });
  if (field.form) {
    field.form.addEventListener("submit", function () {
      show(false);
    });
  }
});
