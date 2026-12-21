# Extend the pinned Core UI target without editing its checkout. Use a private
# include tree too: every translation unit must see the same Widget definition.
function(foldarc_theme)
    find_package(Git REQUIRED)
    set(fa "${CMAKE_CURRENT_FUNCTION_LIST_DIR}")
    set(patch "${fa}/interaction.patch" "${fa}/resize.patch" "${fa}/text_context.patch" "${fa}/widget_lifetime.patch" "${fa}/search_highlights.patch" "${fa}/caret.patch" "${fa}/motion.patch" "${fa}/menu_toolbar.patch" "${fa}/keyboard.patch")
    set(temp "${CMAKE_BINARY_DIR}/foldarc-input")
    set(out "${CMAKE_BINARY_DIR}/foldarc-ui")
    set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${patch}")
    file(GLOB_RECURSE runtime RELATIVE "${CMAKE_SOURCE_DIR}" CONFIGURE_DEPENDS
        "src/ui/*.cpp" "src/ui/*.h" "include/*.h")
    foreach(file IN LISTS runtime)
        configure_file("${CMAKE_SOURCE_DIR}/${file}" "${temp}/${file}" COPYONLY)
    endforeach()
    # This header is created by resize.patch in the private staging tree.
    file(REMOVE "${temp}/src/ui/live_resize.h")
    execute_process(
        COMMAND "${CMAKE_COMMAND}" -E env "GIT_CEILING_DIRECTORIES=${CMAKE_BINARY_DIR}"
            "${GIT_EXECUTABLE}" apply --ignore-space-change ${patch}
        WORKING_DIRECTORY "${temp}" COMMAND_ERROR_IS_FATAL ANY)
    list(APPEND runtime "src/ui/live_resize.h")
    # Only invalidate objects whose patched source actually changed.
    foreach(file IN LISTS runtime)
        configure_file("${temp}/${file}" "${out}/${file}" COPYONLY)
    endforeach()
    get_target_property(units core-ui SOURCES)
    list(TRANSFORM units PREPEND "${out}/" REGEX "^src/ui/")
    set_property(TARGET core-ui PROPERTY SOURCES "${units}")
    target_include_directories(core-ui BEFORE PRIVATE "${out}/src/ui" "${fa}")
    target_sources(core-ui PRIVATE "${fa}/theme.cpp" "${fa}/text_context.cpp" "${fa}/locations.cpp" "${fa}/tab_link.cpp" "${fa}/tab_visual.cpp" "${fa}/keyboard.cpp" "${fa}/shell_actions.cpp" "${fa}/file_details.cpp")

    if(MSVC)
        set_property(SOURCE "${fa}/shell_actions.cpp" APPEND PROPERTY COMPILE_OPTIONS /we4090)
    endif()

    # Compare indexed and unindexed CSS with the actual application rules.
    # This executable is a build-time check, never part of the distribution.
    add_executable(foldarc-style-test EXCLUDE_FROM_ALL
        "${fa}/style_index_test.cpp"
        "${out}/src/ui/css/css_parser.cpp"
        "${out}/src/ui/css/selector.cpp"
        "${out}/src/ui/css/value.cpp"
        "${out}/src/ui/css/cascade.cpp")
    target_compile_features(foldarc-style-test PRIVATE cxx_std_17)
    target_include_directories(foldarc-style-test PRIVATE "${out}/src/ui" "${fa}")

    add_executable(foldarc-input-test EXCLUDE_FROM_ALL "${fa}/input_test.cpp")
    target_compile_features(foldarc-input-test PRIVATE cxx_std_17)
    target_include_directories(foldarc-input-test PRIVATE "${out}/include")
    target_link_libraries(foldarc-input-test PRIVATE core-ui)
endfunction()
cmake_language(DEFER CALL foldarc_theme)
