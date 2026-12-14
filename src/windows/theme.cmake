# Extend the pinned Core UI target without editing its checkout.
function(foldarc_theme)
    target_sources(core-ui PRIVATE "${CMAKE_CURRENT_FUNCTION_LIST_DIR}/theme.cpp")
endfunction()
cmake_language(DEFER CALL foldarc_theme)
